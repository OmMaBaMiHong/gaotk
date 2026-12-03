// Command tokencenter-import-applications reconciles an old Next.js applications.json
// against TOKENCENTER_DATABASE_URL. It is read-only unless -apply is supplied.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/tokencenter"
	_ "github.com/lib/pq"
)

func run() error {
	file := flag.String("file", "", "path to the original applications.json")
	apply := flag.Bool("apply", false, "import missing rows in one transaction")
	flag.Parse()
	if *file == "" || os.Getenv("TOKENCENTER_DATABASE_URL") == "" {
		return errors.New("provide -file and TOKENCENTER_DATABASE_URL")
	}
	source, err := os.Open(*file)
	if err != nil {
		return err
	}
	defer source.Close()
	db, err := sql.Open("postgres", os.Getenv("TOKENCENTER_DATABASE_URL"))
	if err != nil {
		return errors.New("could not open TokenCenter database")
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	result, err := tokencenter.NewSQLStore(db).ReconcileApplicationArchive(ctx, source, *apply)
	if err != nil {
		return err
	}
	fmt.Printf("applied=%t existing=%d new=%d\n", *apply, result.Existing, result.New)
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
