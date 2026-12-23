package creating

import (
	"testing"
	"time"
)

func TestFormatCreateSummary(t *testing.T) {
	for _, engine := range []string{"SQL Server", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			want := engine + " database example created and exported schema objects and table data restored.\n\nTotal time: 1.20s\n"
			if got := formatCreateSummary(engine, "example", 1200*time.Millisecond); got != want {
				t.Fatalf("summary = %q, want %q", got, want)
			}
		})
	}
}
