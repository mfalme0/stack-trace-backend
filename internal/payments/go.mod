module github.com/mfalme0/stack-trace-backend/internal/payments

go 1.23

require (
	github.com/google/uuid v1.5.0
	github.com/mfalme0/stack-trace-backend/internal/platform v0.0.0
	github.com/mfalme0/stack-trace-backend/internal/wallet v0.0.0
)

replace github.com/mfalme0/stack-trace-backend/internal/platform => ../platform
replace github.com/mfalme0/stack-trace-backend/internal/wallet => ../wallet