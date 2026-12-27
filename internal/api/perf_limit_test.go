//go:build !race

package api

import "time"

const max10kMarkReadDuration = 2 * time.Second
