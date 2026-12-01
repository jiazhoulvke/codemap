package cmd

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/search"
	"github.com/jiazhoulvke/codemap/internal/storage"
)

// ExitError lets a command choose its process exit code: 0 success,
// 1 generic error, 2 not found or ambiguous.
type ExitError struct {
	Code int
	Msg  string
}

func (e *ExitError) Error() string { return e.Msg }

func writeJSON(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(b))
	return err
}

func openReadOnly(cfg *config.Config) (*sql.DB, error) {
	db, err := storage.Open(cfg.IndexPath, true)
	if err != nil {
		return nil, fmt.Errorf("index not available (%s); run codemap index first: %w", cfg.IndexPath, err)
	}
	return db, nil
}

func resolveError(err error) error {
	if errors.Is(err, search.ErrNotFound) {
		return &ExitError{Code: 2, Msg: err.Error()}
	}
	var amb *search.AmbiguityError
	if errors.As(err, &amb) {
		var b strings.Builder
		b.WriteString("ambiguous symbol; use --id or --pkg to narrow:\n")
		for _, c := range amb.Candidates {
			b.WriteString("  " + c + "\n")
		}
		return &ExitError{Code: 2, Msg: strings.TrimRight(b.String(), "\n")}
	}
	return err
}
