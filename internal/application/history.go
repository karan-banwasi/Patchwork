package application

import (
	"time"

	"github.com/karan-banwasi/patchwork/internal/history"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
)

func RecordRunHistory(summary upgrade.Summary, managerFilter, mode string) error {
	items := make([]history.Item, 0, len(summary.Results))
	for _, r := range summary.Results {
		item := history.Item{
			Name:        r.Package.Name,
			ID:          r.Package.Id,
			Manager:     r.Package.ManagerName,
			FromVersion: r.Package.Version,
			ToVersion:   r.Package.AvailableVersion,
			Status:      string(r.Status),
			DurationMs:  r.Duration.Milliseconds(),
		}
		if r.Error != nil {
			item.Error = r.Error.Error()
		}
		items = append(items, item)
	}
	return history.Append(history.Entry{
		SchemaVersion: history.SchemaVersion,
		RunID:         history.NewRunID(),
		Timestamp:     time.Now().UTC(),
		Mode:          mode,
		ManagerFilter: managerFilter,
		Items:         items,
		Succeeded:     summary.Succeeded,
		Failed:        summary.Failed,
		Skipped:       summary.Skipped,
	})
}
