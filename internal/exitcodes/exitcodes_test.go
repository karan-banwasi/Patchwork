package exitcodes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
)

func TestDetermine(t *testing.T) {
	tests := []struct {
		name     string
		ctx      context.Context
		err      error
		expected int
	}{
		{
			name:     "nil error is success",
			ctx:      context.Background(),
			err:      nil,
			expected: ExitSuccess,
		},
		{
			name:     "generic error is general error",
			ctx:      context.Background(),
			err:      errors.New("something went wrong"),
			expected: ExitGeneralError,
		},
		{
			name:     "coded error upgrade failure",
			ctx:      context.Background(),
			err:      New(ExitUpgradeFailure, "package failed"),
			expected: ExitUpgradeFailure,
		},
		{
			name:     "wrapped coded error",
			ctx:      context.Background(),
			err:      fmt.Errorf("outer: %w", New(ExitUpgradeFailure, "inner")),
			expected: ExitUpgradeFailure,
		},
		{
			name:     "context canceled in err",
			ctx:      context.Background(),
			err:      context.Canceled,
			expected: ExitCanceled,
		},
		{
			name: "context canceled in context",
			ctx: func() context.Context {
				c, cancel := context.WithCancel(context.Background())
				cancel()
				return c
			}(),
			err:      errors.New("interrupted"),
			expected: ExitCanceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Determine(tt.ctx, tt.err)
			if got != tt.expected {
				t.Errorf("Determine() = %d, expected %d", got, tt.expected)
			}
		})
	}
}

func TestCodedError(t *testing.T) {
	baseErr := errors.New("underlying issue")
	wrapped := Wrap(ExitUpgradeFailure, baseErr)

	if wrapped.Error() != "underlying issue" {
		t.Errorf("expected Error() 'underlying issue', got %q", wrapped.Error())
	}

	var coder ExitCoder
	if !errors.As(wrapped, &coder) {
		t.Fatalf("expected wrapped error to implement ExitCoder")
	}
	if coder.ExitCode() != ExitUpgradeFailure {
		t.Errorf("expected ExitCode %d, got %d", ExitUpgradeFailure, coder.ExitCode())
	}

	if !errors.Is(wrapped, baseErr) {
		t.Errorf("expected errors.Is to match baseErr via Unwrap")
	}

	if Wrap(ExitGeneralError, nil) != nil {
		t.Errorf("expected Wrap(code, nil) to be nil")
	}
}

type customExitCoder struct{ code int }

func (c customExitCoder) Error() string { return "custom coded error" }
func (c customExitCoder) ExitCode() int { return c.code }

func TestDetermine_CanceledNilAndWrappedExecExitError(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	if got := Determine(canceledCtx, nil); got != ExitCanceled {
		t.Errorf("Determine(canceledCtx, nil) = %d, want %d", got, ExitCanceled)
	}

	execErr := exec.CommandContext(t.Context(), os.Args[0], "-invalid-flag-for-exitcode-test").Run()
	if execErr == nil {
		t.Fatal("expected non-zero exit from test binary with invalid flag")
	}
	var exitErr *exec.ExitError
	if !errors.As(execErr, &exitErr) || exitErr.ExitCode() == ExitGeneralError {
		t.Fatalf("expected *exec.ExitError with code != %d, got %v", ExitGeneralError, execErr)
	}

	wrappedExec := fmt.Errorf("subprocess failed: %w", execErr)
	if got := Determine(context.Background(), wrappedExec); got != ExitGeneralError {
		t.Errorf("Determine(wrapped *exec.ExitError) = %d, want %d (must not leak child exit code)", got, ExitGeneralError)
	}

	// Explicit custom ExitCoder (not *exec.ExitError) still takes effect
	if got := Determine(context.Background(), fmt.Errorf("outer: %w", customExitCoder{code: ExitUpgradeFailure})); got != ExitUpgradeFailure {
		t.Errorf("Determine(customExitCoder) = %d, want %d", got, ExitUpgradeFailure)
	}
}
