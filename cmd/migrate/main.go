package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"

	"github.com/pressly/goose/v3"
	_ "github.com/jackc/pgx/v5/stdlib"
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

	// Convert pgx DSN to stdlib DSN
	stdlibDSN := *dsn
	// pgxpool uses the same DSN format as pgx stdlib

	db, err := sql.Open("pgx", stdlibDSN)
	if err != nil {
		fmt.Printf("Failed to open database: %v\n", err)
		os.Exit(1)
	}
	defer db.Close()

	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		fmt.Printf("Failed to connect to database: %v\n", err)
		os.Exit(1)
	}

	goose.SetBaseFS(nil)

	if err := goose.SetDialect("postgres"); err != nil {
		fmt.Printf("Failed to set dialect: %v\n", err)
		os.Exit(1)
	}

	switch *command {
	case "up":
		if err := goose.Up(db, *dir); err != nil {
			fmt.Printf("Migration up failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Migrations applied successfully")
	case "down":
		if err := goose.Down(db, *dir); err != nil {
			fmt.Printf("Migration down failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Migration rolled back successfully")
	case "status":
		if err := goose.Status(db, *dir); err != nil {
			fmt.Printf("Migration status failed: %v\n", err)
			os.Exit(1)
		}
	case "create":
		if *name == "" {
			fmt.Println("Migration name is required for create command")
			os.Exit(1)
		}
		if err := goose.Create(db, *dir, *name, "sql"); err != nil {
			fmt.Printf("Migration create failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Migration created: %s\n", *name)
	default:
		fmt.Printf("Unknown command: %s\n", *command)
		os.Exit(1)
	}
}