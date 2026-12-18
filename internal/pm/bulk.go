package pm

import (
	"context"
	"fmt"
	"strings"
)

type bulkKey struct{}
type inventoryCheck struct {
	list     func(context.Context) (map[string]string, error)
	versions map[string]PackageUpdate
}

func WithBulkInventory(ctx context.Context, list func(context.Context) (map[string]string, error), versions map[string]PackageUpdate) context.Context {
	return context.WithValue(ctx, bulkKey{}, inventoryCheck{list, versions})
}

// RunDetailedBulk validates ids, attempts a single bulk upgrade via bulkFn, and if
// that fails (without context cancellation), falls back to upgrading each package
// individually via singleFn so per-package outcomes and history are preserved.
func RunDetailedBulk(
	ctx context.Context,
	ids []string,
	validate func(string) error,
	bulkFn func(context.Context, []string) error,
	singleFn func(context.Context, string) error,
) ([]BulkPackageResult, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	for _, id := range ids {
		if err := validate(id); err != nil {
			return nil, err
		}
	}
	if len(ids) == 1 {
		err := singleFn(ctx, ids[0])
		return []BulkPackageResult{{
			ID:        ids[0],
			Succeeded: err == nil,
			Error:     err,
		}}, nil
	}

	if err := bulkFn(ctx, ids); err == nil {
		results := make([]BulkPackageResult, len(ids))
		for i, id := range ids {
			results[i] = BulkPackageResult{ID: id, Succeeded: true}
		}
		return results, nil
	} else if ctx.Err() != nil {
		results := make([]BulkPackageResult, len(ids))
		for i, id := range ids {
			results[i] = BulkPackageResult{ID: id, Succeeded: false, Error: err}
		}
		return results, nil
	}

	check, verify := ctx.Value(bulkKey{}).(inventoryCheck)
	var current map[string]string
	if verify {
		var err error
		current, err = check.list(ctx)
		if err != nil {
			return nil, fmt.Errorf("bulk operation failed; cannot determine safe retries: %w", err)
		}
	}
	results := make([]BulkPackageResult, len(ids))
	for i, id := range ids {
		if verify {
			key := strings.ToLower(id)
			p := check.versions[key]
			v := current[key]
			if v != "" && v == p.AvailableVersion {
				results[i] = BulkPackageResult{ID: id, Succeeded: true}
				continue
			}
			if v == "" || v != p.Version {
				results[i] = BulkPackageResult{ID: id, Error: fmt.Errorf("cannot safely retry %s after partial upgrade", id)}
				continue
			}
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			results[i] = BulkPackageResult{ID: id, Succeeded: false, Error: ctxErr}
			continue
		}
		err := singleFn(ctx, id)
		results[i] = BulkPackageResult{
			ID:        id,
			Succeeded: err == nil,
			Error:     err,
		}
	}
	return results, nil
}
