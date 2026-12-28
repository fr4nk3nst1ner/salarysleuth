package models

import (
	"fmt"
	"testing"
)

func TestSourceStatus(t *testing.T) {
	for _, test := range []struct {
		err  error
		want string
	}{{nil, "success"}, {fmt.Errorf("failed"), "failed"}, {&CoverageError{Completed: 0, Failed: 2}, "failed"}, {&CoverageError{Completed: 1, Failed: 1}, "partial"}} {
		if got := SourceStatus(test.err); got != test.want {
			t.Fatalf("got %s, want %s", got, test.want)
		}
	}
}
