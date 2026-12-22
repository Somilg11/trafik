#!/usr/bin/env python3
"""Dependency-free Lua verification against a disposable real Redis.

Run from the repository root: python3 redisstore/testdata/check_lua.py
Requires Go, Python 3 and redis-server. No external Redis URLs are accepted.
This supplements, and does not replace, the go-redis integration tests.
"""
import concurrent.futures
import json
import os
from pathlib import Path
import random
import socket
import subprocess
import tempfile
import time


class Client:
    def __init__(self, path):
        self.connection = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.connection.settimeout(5)
        self.connection.connect(path)
        self.reader = self.connection.makefile('rb')

    def command(self, *args):
        parts = [str(value).encode() for value in args]
        request = b'*%d\r\n' % len(parts)
        request += b''.join(b'$%d\r\n' % len(value) + value + b'\r\n' for value in parts)
        self.connection.sendall(request)
        return self.read()

    def read(self):
        line = self.reader.readline()
        kind, value = line[:1], line[1:-2]
        if kind == b'-':
            raise RuntimeError(value.decode())
        if kind == b':':
            return int(value)
        if kind == b'+':
            return value.decode()
        if kind == b'$':
            size = int(value)
            if size == -1:
                return None
            data = self.reader.read(size)
            assert self.reader.read(2) == b'\r\n'
            return data.decode()
        if kind == b'*':
            return [self.read() for _ in range(int(value))]
        raise RuntimeError('Invalid RESP response: ' + repr(line))

    def close(self):
        self.reader.close()
        self.connection.close()


def main():
    source = Path('redisstore/decision.lua').read_text()
    clock_line = "local clock = redis.call('TIME')"
    assert source.count(clock_line) == 1
    controlled = source.replace(clock_line, 'local clock = {ARGV[6], ARGV[7]}')
    algorithms = ['fixed-window', 'sliding-window-log', 'sliding-window-counter',
                  'token-bucket', 'leaky-bucket', 'gcra']
    scenarios = []
    randomizer = random.Random(2401)
    for algorithm in algorithms:
        for limit, window in [(10, 1000000), (3, 1000000), (1000000, 3600000000)]:
            capacity = limit
            events = [{'at': 0, 'key': 'k', 'cost': 1},
                      {'at': 0, 'key': 'k', 'cost': capacity - 1},
                      {'at': 0, 'key': 'k', 'cost': 1},
                      {'at': window - 1, 'key': 'k', 'cost': capacity},
                      {'at': window, 'key': 'k', 'cost': capacity},
                      {'at': window, 'key': 'k', 'cost': 1}]
            timestamp = window
            for _ in range(150):
                timestamp += randomizer.randrange(0, window // 3 + 1)
                events.append({'at': timestamp, 'key': randomizer.choice(['k', 'other']),
                               'cost': randomizer.randint(1, capacity)})
            scenarios.append(dict(algorithm=algorithm, limit=limit, window_us=window,
                                  burst=0 if algorithm in algorithms[:3] else capacity,
                                  events=events))
    expected = json.loads(subprocess.check_output(
        ['go', 'run', 'redisstore/testdata/oracle.go'], input=json.dumps(scenarios).encode()))
    with tempfile.TemporaryDirectory(prefix='trafik-lua-') as directory:
        path = str(Path(directory) / 'redis.sock')
        log = open(Path(directory) / 'redis.log', 'wb')
        server = subprocess.Popen(['redis-server', '--port', '0', '--unixsocket', path,
                                   '--unixsocketperm', '700', '--save', '', '--appendonly', 'no',
                                   '--maxmemory-policy', 'noeviction'], stdout=log, stderr=log)
        clients = []
        try:
            for _ in range(500):
                if Path(path).exists():
                    break
                if server.poll() is not None:
                    raise RuntimeError('Redis startup failed: ' + Path(directory, 'redis.log').read_text())
                time.sleep(.01)
            clients = [Client(path), Client(path)]
            print(clients[0].command('INFO', 'server').split('redis_version:')[1].splitlines()[0])
            checked = 0
            for number, (scenario, decisions) in enumerate(zip(scenarios, expected)):
                resets = {}
                for i, (event, want) in enumerate(zip(scenario['events'], decisions)):
                    client = clients[i % 2]
                    state = f"oracle:{number}:{event['key']}:state"
                    events = f"oracle:{number}:{event['key']}:events"
                    if resets.get(event['key'], event['at'] + 1) <= event['at']:
                        client.command('DEL', state, events)
                    got = client.command('EVAL', controlled, 2, state, events,
                                         scenario['algorithm'], scenario['limit'], scenario['window_us'],
                                         scenario['burst'], event['cost'],
                                         event['at'] // 1000000, event['at'] % 1000000)
                    assert got == want, (scenario['algorithm'], number, i, got, want)
                    resets[event['key']] = got[3]
                    if scenario['algorithm'] == 'sliding-window-log' and i == 1:
                        assert client.command('ZCARD', events) == 2, 'Identical timestamps overwrote events'
                    checked += 1
            # Two simultaneous independent clients, with a fixed script timestamp.
            def concurrent_admission(client):
                return sum(client.command('EVAL', controlled, 2, 'race:state', 'race:events',
                                          'sliding-window-log', 100, 1000000, 0, 1, 0, 0)[0]
                           for _ in range(100))
            with concurrent.futures.ThreadPoolExecutor(max_workers=2) as executor:
                assert sum(executor.map(concurrent_admission, clients)) == 100
            # Exercise unmodified server TIME, real key expiry, and a second client.
            for algorithm in algorithms:
                keys = [f'expiry:{algorithm}:state', f'expiry:{algorithm}:events']
                got = clients[0].command('EVAL', source, 2, *keys, algorithm, 1, 20000, 1, 1)
                assert got[0] == 1
                time.sleep(.08)
                assert clients[1].command('EXISTS', *keys) == 0
                assert clients[1].command('EVAL', source, 2, *keys, algorithm, 1, 20000, 1, 1)[0] == 1
            print(f'PASS: {checked} Lua/Go oracle decisions, identical timestamps, '
                  'two-client concurrent quota, six-policy real-time expiry')
        finally:
            for client in clients:
                client.close()
            server.terminate()
            server.wait(timeout=5)
            log.close()


if __name__ == '__main__':
    main()
