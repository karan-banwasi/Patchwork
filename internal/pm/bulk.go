package pm

import "context"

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

	results := make([]BulkPackageResult, len(ids))
	for i, id := range ids {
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
