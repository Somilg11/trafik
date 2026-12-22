// Package redisstore provides atomic, server-timed Redis admission decisions.
// It supports one Redis deployment shared by multiple application instances.
// Redis Cluster and multi-region consistency are not supported or tested.
package redisstore

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/Somilg11/trafik"
	"github.com/redis/go-redis/v9"
)

//go:embed decision.lua
var source string

// Store holds immutable policy configuration and a caller-owned Redis client.
// It never closes the client and does not retry failed script invocations.
type Store struct {
	client *redis.Client
	config trafik.Config
	prefix string
}

// New validates a policy and namespace. Configure the client with MaxRetries: -1
// to disable go-redis retries; otherwise New rejects it. A timeout can mean the
// script committed but its response was lost. Retrying could charge twice.
// Clock and MaxKeys are memory-only and must be unset. Redis memory capacity
// must be managed with a noeviction policy to prevent silent quota resets.
func New(client *redis.Client, namespace string, config trafik.Config) (*Store, error) {
	if client == nil {
		return nil, fmt.Errorf("trafik: nil Redis client")
	}
	// go-redis normalizes MaxRetries: -1 to zero on client construction.
	if client.Options().MaxRetries != 0 {
		return nil, fmt.Errorf("trafik: Redis client must use MaxRetries: -1")
	}
	if len(namespace) == 0 || len(namespace) > 128 {
		return nil, fmt.Errorf("trafik: namespace must contain 1 to 128 bytes")
	}
	if config.Clock != nil || config.MaxKeys != 0 {
		return nil, fmt.Errorf("trafik: Redis does not support Clock or MaxKeys")
	}
	c, err := config.Normalize()
	if err != nil {
		return nil, err
	}
	policy := fmt.Sprintf("v1:%s:%d:%d:%d", c.Algorithm, c.Limit, c.Window.Microseconds(), c.Burst)
	// Fixed-width hashes isolate arbitrary namespaces, identities and policies.
	ns := sha256.Sum256([]byte(namespace))
	p := sha256.Sum256([]byte(policy))
	return &Store{client: client, config: c, prefix: "trafik:" + hex.EncodeToString(ns[:]) + ":" + hex.EncodeToString(p[:]) + ":"}, nil
}

// Allow is shorthand for AllowN with cost 1.
func (s *Store) Allow(ctx context.Context, key string) (trafik.Decision, error) {
	return s.AllowN(ctx, key, 1)
}

// AllowN executes exactly one EVAL command. State changes, pruning, server time,
// sequence allocation and expiry are part of the same atomic Lua script.
// All errors fail closed; callers must not treat them as ordinary denials.
func (s *Store) AllowN(ctx context.Context, key string, cost int64) (trafik.Decision, error) {
	if err := ctx.Err(); err != nil {
		return trafik.Decision{}, err
	}
	if err := trafik.ValidateRequest(s.config, key, cost); err != nil {
		return trafik.Decision{}, err
	}
	hash := sha256.Sum256([]byte(key))
	base := s.prefix + hex.EncodeToString(hash[:])
	values, err := s.client.Eval(ctx, source, []string{base + ":state", base + ":events"}, string(s.config.Algorithm), s.config.Limit, s.config.Window.Microseconds(), s.config.Burst, cost).Int64Slice()
	if err != nil {
		return trafik.Decision{}, fmt.Errorf("trafik: Redis decision: %w", err)
	}
	if len(values) != 4 {
		return trafik.Decision{}, fmt.Errorf("trafik: invalid Redis response")
	}
	return trafik.Decision{Allowed: values[0] == 1, Remaining: values[1], RetryAfter: time.Duration(values[2]) * time.Microsecond, ResetAt: time.UnixMicro(values[3]).UTC()}, nil
}
