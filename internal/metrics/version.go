package metrics

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
)

// The files that decide what FromRecords and Aggregate return.
//
//go:embed aggregate.go dataset.go flat.go memory.go
var reportSources embed.FS

// ReportVersion identifies the aggregation code of this build: a report kept
// from a run is reused only by a build with the same version.
func ReportVersion() string {
	h := sha256.New()
	for _, name := range []string{"aggregate.go", "dataset.go", "flat.go", "memory.go"} {
		b, err := reportSources.ReadFile(name)
		if err != nil {
			return "" // never reused
		}
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}
