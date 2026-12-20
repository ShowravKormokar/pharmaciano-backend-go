package jobs

import (
	"testing"
	"time"

	"backend/internal/platform/config"
)

func TestRedisOptionsUseConfiguredConnectionLimits(t *testing.T) {
	redisCfg := config.RedisConfig{
		Host:         "redis.internal",
		Port:         6380,
		Password:     "secret",
		PoolSize:     17,
		DialTimeout:  2 * time.Second,
		ReadTimeout:  4 * time.Second,
		WriteTimeout: 5 * time.Second,
	}
	jobsCfg := config.AsynqConfig{RedisDB: 3}

	got := redisOptions(redisCfg, jobsCfg)
	if got.Addr != "redis.internal:6380" ||
		got.Password != redisCfg.Password ||
		got.DB != jobsCfg.RedisDB ||
		got.PoolSize != redisCfg.PoolSize ||
		got.DialTimeout != redisCfg.DialTimeout ||
		got.ReadTimeout != redisCfg.ReadTimeout ||
		got.WriteTimeout != redisCfg.WriteTimeout {
		t.Fatalf("redisOptions() = %#v, does not preserve configured connection settings", got)
	}
}

func TestRetryDelayUsesExponentialBackoffWithinConfiguredBounds(t *testing.T) {
	initial, maximum := time.Second, 4*time.Second
	delay := retryDelay(initial, maximum)

	for _, attempt := range []int{1, 2, 3, 10} {
		got := delay(attempt, nil, nil)
		if got < initial/2 || got > maximum {
			t.Errorf("retry delay for attempt %d = %s, want between %s and %s", attempt, got, initial/2, maximum)
		}
	}
}

func TestValidateRedisConfigRejectsUnboundedTimeouts(t *testing.T) {
	cfg := config.RedisConfig{
		Host:         "redis.internal",
		Port:         6379,
		DialTimeout:  time.Second,
		ReadTimeout:  time.Second,
		WriteTimeout: time.Second,
	}
	cfg.ReadTimeout = -1

	if err := validateRedisConfig(cfg); err == nil {
		t.Fatal("expected negative Redis timeout to be rejected")
	}
}
