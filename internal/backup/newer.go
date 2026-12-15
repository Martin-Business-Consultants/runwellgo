package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The Rails core's 6.0 renamed engagements to works and todos to tasks, down
// to the schema (assignments.todo_id became task_id). This build opens the
// layout from before it, so a database from Rails 6 or later can't start
// here: an import refuses one, and a start that finds one in place (an
// import from before that check) puts back the install it replaced.

// ErrNewerRails says a database is in the Rails core's 6.0 layout.
var ErrNewerRails = errors.New("it's from Runwell 6 or later (works and tasks), which this Runwell can't open yet")

// newerRails is whether the database at path is in that layout: a tasks
// table and no todos.
func newerRails(ctx context.Context, path string) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		return false, nil //nolint:nilerr // no database, nothing to tell
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return false, err
	}
	defer db.Close()
	return newerRailsDB(ctx, db)
}

func newerRailsDB(ctx context.Context, db *sql.DB) (bool, error) {
	var tasks, todos int
	err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'tasks'),
		(SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'todos')`).Scan(&tasks, &todos)
	return tasks > 0 && todos == 0, err
}

// RestoreReplaced puts back the install an import replaced when the database
// in place is one this build can't open (ErrNewerRails): the newest
// DATA_DIR/replaced-<time>/ holding a database that isn't, while the one in
// place, with its files, moves to DATA_DIR/rejected-<time>/. It answers the
// folder restored from and the one set aside, both "" when nothing changed.
func RestoreReplaced(ctx context.Context, dataDir string) (from, rejected string, err error) {
	current := filepath.Join(dataDir, Database)
	if bad, err := newerRails(ctx, current); err != nil || !bad {
		return "", "", err
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return "", "", err
	}
	var kept []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "replaced-") {
			kept = append(kept, e.Name())
		}
	}
	// Newest first: the names are their times.
	slices.Sort(kept)
	slices.Reverse(kept)
	for _, name := range kept {
		db := filepath.Join(dataDir, name, Database)
		if _, err := os.Stat(db); err != nil {
			continue
		}
		if bad, err := newerRails(ctx, db); err != nil || bad {
			continue
		}
		from = filepath.Join(dataDir, name)
		break
	}
	if from == "" {
		return "", "", fmt.Errorf("the database in %s: %w, and no install an import replaced is kept there to put back", dataDir, ErrNewerRails)
	}
	rejected = filepath.Join(dataDir, "rejected-"+time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(rejected, 0o750); err != nil {
		return "", "", err
	}
	if err := moveInstall(dataDir, rejected); err != nil {
		return "", "", fmt.Errorf("setting the database aside: %w", err)
	}
	if err := moveInstall(from, dataDir); err != nil {
		return "", "", fmt.Errorf("putting %s back: %w (the rejected one is in %s)", from, err, rejected)
	}
	_ = os.Remove(from)
	return from, rejected, nil
}

// moveInstall moves an install's database (with SQLite's journal files) and
// its stored files' folders from one directory to another.
func moveInstall(from, to string) error {
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, Database) || (e.IsDir() && blobDir.MatchString(name)) {
			if err := os.Rename(filepath.Join(from, name), filepath.Join(to, name)); err != nil {
				return fmt.Errorf("moving %s: %w", name, err)
			}
		}
	}
	return nil
}
