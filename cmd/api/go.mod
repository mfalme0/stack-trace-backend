module github.com/mfalme0/stack-trace-backend/cmd/api

go 1.23

require (
	github.com/mfalme0/stack-trace-backend/internal/auth v0.0.0
	github.com/mfalme0/stack-trace-backend/internal/accounts v0.0.0
	github.com/mfalme0/stack-trace-backend/internal/outbox v0.0.0
	github.com/mfalme0/stack-trace-backend/internal/platform v0.0.0
	github.com/go-chi/chi/v5 v5.1.0
	github.com/google/uuid v1.5.0
	github.com/jackc/pgx/v5 v5.5.5
)

replace (
	github.com/mfalme0/stack-trace-backend/internal/auth => ../../internal/auth
	github.com/mfalme0/stack-trace-backend/internal/accounts => ../../internal/accounts
	github.com/mfalme0/stack-trace-backend/internal/outbox => ../../internal/outbox
	github.com/mfalme0/stack-trace-backend/internal/platform => ../../internal/platform
)