package media

import (
	"context"
	"database/sql"
	"testing"
)

// SetConvertDamage runs a statement on the next conversions' results before they
// are checked.
func SetConvertDamage(t *testing.T, statement string) {
	beforeCheck = func(ctx context.Context, c *sql.Conn) error {
		_, err := c.ExecContext(ctx, statement)
		return err
	}
	t.Cleanup(func() { beforeCheck = nil })
}

// SetBeforeSwap runs fn when the next conversion has closed both files.
func SetBeforeSwap(t *testing.T, fn func()) {
	beforeSwap = fn
	t.Cleanup(func() { beforeSwap = nil })
}

// SetBeforeSync runs fn when the next conversion is about to write its result to
// the disk.
func SetBeforeSync(t *testing.T, fn func()) {
	beforeSync = fn
	t.Cleanup(func() { beforeSync = nil })
}

func StartupTagIndexes() []string { return startupTagIndexes }

// SetBetweenRenames runs fn while there is no library in its place.
func SetBetweenRenames(t *testing.T, fn func()) {
	betweenRenames = fn
	t.Cleanup(func() { betweenRenames = nil })
}
