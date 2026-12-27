//go:build race

package api

import "time"

// Race instrumentation slows pure-Go SQLite writes significantly; keep strict 2s limit for non-race runs.
const max10kMarkReadDuration = 15 * time.Second
