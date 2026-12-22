module github.com/mfalme0/stack-trace-backend/internal/auth

go 1.23

require (
	github.com/golang-jwt/jwt/v5 v5.2.0
	github.com/google/uuid v1.5.0
	github.com/mfalme0/stack-trace-backend/internal/platform v0.0.0
	golang.org/x/crypto v0.21.0
)

replace github.com/mfalme0/stack-trace-backend/internal/platform => ../platform