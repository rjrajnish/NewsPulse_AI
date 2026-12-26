package ingest

import "github.com/redis/go-redis/v9"

func xread(consumer string) *redis.XReadGroupArgs {
	return &redis.XReadGroupArgs{Group: Group, Consumer: consumer, Streams: []string{Stream, ">"}, Count: 1, Block: -1}
}
