package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
	_ "github.com/pressly/goose/v3/postgres"
)

func main() {
	var (
		dir     = flag.String("dir", "../../migrations", "migrations directory")
		dsn     = flag.String("dsn", "", "database DSN")
		command = flag.String("cmd", "up", "migration command (up, down, status, create)")
		name    = flag.String("name", "", "migration name (for create command)")
	)
	flag.Parse()

	if *dsn == "" {
		*dsn = os.Getenv("DATABASE_DSN")
	}
	if *dsn == "" {
		fmt.Println("DATABASE_DSN environment variable or -dsn flag is required")
		os.Exit(1)
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, *dsn)
	if err != nil {
		fmt.Printf("Failed to connect to database: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	db := pool.Acquire(ctx)
	defer db.Release()

	goose.SetBaseFS(nil)

	if err := goose.SetDialect("postgres"); err != nil {
		fmt.Printf("Failed to set dialect: %v\n", err)
		os.Exit(1)
	}

	switch *command {
	case "up":
		if err := goose.Up(db.Conn(), *dir); err != nil {
			fmt.Printf("Migration up failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Migrations applied successfully")
	case "down":
		if err := goose.Down(db.Conn(), *dir); err != nil {
			fmt.Printf("Migration down failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Migration rolled back successfully")
	case "status":
		if err := goose.Status(db.Conn(), *dir); err != nil {
			fmt.Printf("Migration status failed: %v\n", err)
			os.Exit(1)
		}
	case "create":
		if *name == "" {
			fmt.Println("Migration name is required for create command")
			os.Exit(1)
		}
		if err := goose.Create(db.Conn(), *dir, *name, "sql"); err != nil {
			fmt.Printf("Migration create failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Migration created: %s\n", *name)
	default:
		fmt.Printf("Unknown command: %s\n", *command)
		os.Exit(1)
	}
}