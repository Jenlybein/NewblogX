//go:build integration

// Package rediscontainer 用 testcontainers 起一个真实 Redis 7.4 容器，供运行态与原子额度集成测试使用。
//
// 优先级：BLOGX_REDIS_ADDR 环境变量 > testcontainers 自动启动。
// 没有 Docker 时 t.Skip，不阻断本地普通开发。
package rediscontainer

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const image = "redis:7.4-alpine"

// Client 返回连向真实 Redis 7.4 实例的客户端；测试结束自动关闭客户端并清理容器。
func Client(t *testing.T) *redis.Client {
	t.Helper()

	if shared := strings.TrimSpace(os.Getenv("BLOGX_REDIS_ADDR")); shared != "" {
		client := redis.NewClient(&redis.Options{Addr: shared})
		t.Cleanup(func() { _ = client.Close() })
		return client
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	ctr, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        image,
			ExposedPorts: []string{"6379/tcp"},
			WaitingFor:   wait.ForListeningPort("6379/tcp").WithStartupTimeout(90 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		t.Skipf("Docker/testcontainers 不可用，跳过真实 Redis 集成测试: %v", err)
	}
	t.Cleanup(func() {
		if err := testcontainers.TerminateContainer(ctr); err != nil {
			t.Logf("终止 Redis 容器失败: %v", err)
		}
	})

	host, err := ctr.Host(ctx)
	if err != nil {
		t.Fatalf("取 Redis 容器 host 失败: %v", err)
	}
	port, err := ctr.MappedPort(ctx, "6379/tcp")
	if err != nil {
		t.Fatalf("取 Redis 容器端口失败: %v", err)
	}

	client := redis.NewClient(&redis.Options{Addr: net.JoinHostPort(host, port.Port())})
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		t.Fatalf("连接 Redis 容器失败: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}
