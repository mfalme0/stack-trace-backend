module github.com/mfalme0/stack-trace-backend/internal/compatibility

go 1.23

require (
	github.com/mfalme0/stack-trace-backend/internal/platform v0.0.0
	github.com/google/uuid v1.5.0
	github.com/jackc/pgx/v5 v5.5.5
)

replace github.com/mfalme0/stack-trace-backend/internal/platform => ../platform