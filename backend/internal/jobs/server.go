package jobs

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"backend/internal/common/constants"
	"backend/internal/platform/config"

	"github.com/hibiken/asynq"
)

type Server struct {
	server *asynq.Server
}

func NewServer(redisCfg config.RedisConfig, jobsCfg config.AsynqConfig) (*Server, error) {
	if err := validateRedisConfig(redisCfg); err != nil {
		return nil, err
	}
	if jobsCfg.Concurrency < 1 {
		return nil, errors.New("jobs: concurrency must be positive")
	}
	if jobsCfg.RedisDB < 0 || jobsCfg.Retry.MaxRetries < 0 {
		return nil, errors.New("jobs: Redis DB and maximum retries must be non-negative")
	}
	if jobsCfg.Retry.InitialDelay <= 0 ||
		jobsCfg.Retry.MaxDelay < jobsCfg.Retry.InitialDelay {
		return nil, errors.New("jobs: retry initial delay must be positive and max delay must be >= initial delay")
	}
	if len(jobsCfg.Queues) == 0 {
		return nil, errors.New("jobs: at least one queue is required")
	}
	if jobsCfg.Queues[constants.QueueDefault] < 1 {
		return nil, errors.New("jobs: default queue must have a positive weight")
	}
	for name, weight := range jobsCfg.Queues {
		if strings.TrimSpace(name) == "" || weight < 1 {
			return nil, fmt.Errorf("jobs: invalid queue %q weight %d", name, weight)
		}
	}
	server := asynq.NewServer(redisOptions(redisCfg, jobsCfg), asynq.Config{
		Concurrency:    jobsCfg.Concurrency,
		Queues:         jobsCfg.Queues,
		StrictPriority: jobsCfg.StrictPriority,
		RetryDelayFunc: retryDelay(jobsCfg.Retry.InitialDelay, jobsCfg.Retry.MaxDelay),
	})
	return &Server{server: server}, nil
}

func retryDelay(initial, maximum time.Duration) asynq.RetryDelayFunc {
	return func(attempt int, _ error, _ *asynq.Task) time.Duration {
		delay := initial
		for i := 1; i < attempt && delay < maximum; i++ {
			if delay > maximum/2 {
				delay = maximum
				break
			}
			delay *= 2
		}
		if delay > maximum {
			delay = maximum
		}
		jitterWindow := delay / 2
		return delay - jitterWindow + time.Duration(rand.Int63n(int64(jitterWindow)+1))
	}
}

func (s *Server) Start(handler asynq.Handler) error {
	if s == nil || s.server == nil {
		return errors.New("jobs: server is not initialized")
	}
	if handler == nil {
		return errors.New("jobs: handler is required")
	}
	return s.server.Start(handler)
}

func (s *Server) Shutdown() {
	if s != nil && s.server != nil {
		s.server.Shutdown()
	}
}
