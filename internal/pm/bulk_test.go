package pm

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestRunDetailedBulk(t *testing.T) {
	validate := func(id string) error {
		if strings.HasPrefix(id, "-") {
			return errors.New("invalid id")
		}
		return nil
	}

	t.Run("empty", func(t *testing.T) {
		res, err := RunDetailedBulk(context.Background(), nil, validate, nil, nil)
		if err != nil || len(res) != 0 {
			t.Fatalf("expected nil, nil; got %+v, %v", res, err)
		}
	})

	t.Run("invalid id rejects upfront", func(t *testing.T) {
		bulkCalled := false
		res, err := RunDetailedBulk(context.Background(), []string{"good", "-bad"}, validate,
			func(context.Context, []string) error { bulkCalled = true; return nil },
			func(context.Context, string) error { return nil },
		)
		if err == nil || len(res) != 0 || bulkCalled {
			t.Fatalf("expected validation error before bulk execution")
		}
	})

	t.Run("single item invokes singleFn directly", func(t *testing.T) {
		var singleCalls []string
		bulkCalled := false
		res, err := RunDetailedBulk(context.Background(), []string{"pkg1"}, validate,
			func(context.Context, []string) error { bulkCalled = true; return nil },
			func(_ context.Context, id string) error { singleCalls = append(singleCalls, id); return nil },
		)
		if err != nil || bulkCalled || len(singleCalls) != 1 || len(res) != 1 || !res[0].Succeeded {
			t.Fatalf("unexpected single result: res=%+v, err=%v, bulk=%v", res, err, bulkCalled)
		}
	})

	t.Run("bulk success skips single fallback", func(t *testing.T) {
		singleCalled := false
		res, err := RunDetailedBulk(context.Background(), []string{"a", "b"}, validate,
			func(context.Context, []string) error { return nil },
			func(context.Context, string) error { singleCalled = true; return nil },
		)
		if err != nil || singleCalled || len(res) != 2 || !res[0].Succeeded || !res[1].Succeeded {
			t.Fatalf("unexpected bulk success result: %+v, err=%v", res, err)
		}
	})

	t.Run("bulk failure falls back to per-package execution", func(t *testing.T) {
		failB := errors.New("b failed")
		res, err := RunDetailedBulk(context.Background(), []string{"a", "b", "c"}, validate,
			func(context.Context, []string) error { return errors.New("batch failed") },
			func(_ context.Context, id string) error {
				if id == "b" {
					return failB
				}
				return nil
			},
		)
		if err != nil || len(res) != 3 {
			t.Fatalf("expected 3 results, got %+v, err=%v", res, err)
		}
		if !res[0].Succeeded || res[1].Succeeded || !errors.Is(res[1].Error, failB) || !res[2].Succeeded {
			t.Errorf("unexpected per-package results: %+v", res)
		}
	})

	t.Run("canceled context skips fallback", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		singleCalled := false
		res, err := RunDetailedBulk(ctx, []string{"a", "b"}, validate,
			func(context.Context, []string) error {
				cancel()
				return context.Canceled
			},
			func(context.Context, string) error {
				singleCalled = true
				return nil
			},
		)
		if err != nil || singleCalled || len(res) != 2 || res[0].Succeeded || res[1].Succeeded {
			t.Fatalf("expected canceled results without fallback, got %+v, err=%v, single=%v", res, err, singleCalled)
		}
	})
}

func TestPartialBulkReconciliation(t *testing.T) {
	ctx := WithBulkInventory(t.Context(), func(context.Context) (map[string]string, error) { return map[string]string{"a": "2", "b": "1"}, nil }, map[string]PackageUpdate{"a": {Version: "1", AvailableVersion: "2"}, "b": {Version: "1", AvailableVersion: "2"}})
	var retried []string
	res, err := RunDetailedBulk(ctx, []string{"a", "b"}, ValidateGenericID, func(context.Context, []string) error { return errors.New("partial") }, func(_ context.Context, id string) error { retried = append(retried, id); return nil })
	if err != nil || len(retried) != 1 || retried[0] != "b" || !res[0].Succeeded || !res[1].Succeeded {
		t.Fatal(res, err, retried)
	}
}
