package testmigrate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"
)

func migrationsDir() (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", fmt.Errorf("testmigrate: cannot resolve caller path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "../../../migrations")), nil
}

// Up applies all *.up.sql migrations in ascending sequence order.
func Up(ctx context.Context, pool *pgxpool.Pool) error {
	dir, err := migrationsDir()
	if err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.up.sql"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("testmigrate: no up migrations found in %s", dir)
	}
	slices.Sort(files)
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("testmigrate: read %s: %w", filepath.Base(path), err)
		}
		if _, err := pool.Exec(ctx, string(raw)); err != nil {
			return fmt.Errorf("testmigrate: exec %s: %w", filepath.Base(path), err)
		}
	}
	return nil
}

// Down applies all *.down.sql migrations in descending sequence order.
func Down(ctx context.Context, pool *pgxpool.Pool) error {
	dir, err := migrationsDir()
	if err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.down.sql"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("testmigrate: no down migrations found in %s", dir)
	}
	slices.Sort(files)
	slices.Reverse(files)
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("testmigrate: read %s: %w", filepath.Base(path), err)
		}
		if _, err := pool.Exec(ctx, string(raw)); err != nil {
			return fmt.Errorf("testmigrate: exec %s: %w", filepath.Base(path), err)
		}
	}
	return nil
}
