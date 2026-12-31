package api

import (
	"strings"

	"github.com/fssrepository/myscoutee-base/server/go/domain/notifications/document"
)

const defaultWeeklySize = 6

// Read the original stock range as the Game default on pre-upgrade databases.
// New edits must specify two identical, even limits.
func WeeklyRoomSize(fields []document.ParameterField, stored bool) (int, bool) {
	var minSize, maxSize *document.ParameterField
	for i := range fields {
		field := &fields[i]
		switch strings.TrimSpace(field.Key) {
		case "jobs.process.randomGroups.minRoomSize":
			if minSize != nil {
				return 0, false
			}
			minSize = field
		case "jobs.process.randomGroups.maxRoomSize":
			if maxSize != nil {
				return 0, false
			}
			maxSize = field
		}
	}
	if minSize == nil && maxSize == nil {
		return defaultWeeklySize, true
	}
	if minSize == nil || maxSize == nil || minSize.NumberValue == nil || maxSize.NumberValue == nil {
		return 0, false
	}
	lo, hi := *minSize.NumberValue, *maxSize.NumberValue
	if stored && lo == 2 && hi == 4 {
		return defaultWeeklySize, true
	}
	n := int(lo)
	return n, lo == hi && n >= 2 && n%2 == 0 && float64(n) == lo
}
