package grpcx

import (
	"context"

	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

// DatabaseHealth exposes a live database probe alongside the normal service health check.
type DatabaseHealth struct {
	healthpb.HealthServer
	Ping func(context.Context) error
}

func (h DatabaseHealth) Check(ctx context.Context, req *healthpb.HealthCheckRequest) (*healthpb.HealthCheckResponse, error) {
	if req.GetService() != "postgres" {
		return h.HealthServer.Check(ctx, req)
	}
	state := healthpb.HealthCheckResponse_SERVING
	if err := h.Ping(ctx); err != nil {
		state = healthpb.HealthCheckResponse_NOT_SERVING
	}
	return &healthpb.HealthCheckResponse{Status: state}, nil
}
