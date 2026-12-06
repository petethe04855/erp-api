package postgres

import (
	"strings"
	"time"
)

var bangkokLoc = time.FixedZone("Asia/Bangkok", 7*3600)

// bangkokLocation returns the fixed Asia/Bangkok (UTC+7) timezone.
func bangkokLocation() *time.Location {
	return bangkokLoc
}

// escapeLike escapes \, %, and _ wildcards for safe SQL LIKE / ILIKE queries
// paired with ESCAPE '\'.
func escapeLike(s string) string {
	return strings.NewReplacer(
		`\`, `\\`,
		`%`, `\%`,
		`_`, `\_`,
	).Replace(s)
}

// likePattern wraps a trimmed search string with %...% after escaping wildcards.
func likePattern(s string) string {
	return "%" + escapeLike(strings.TrimSpace(s)) + "%"
}

// calcOffset returns a non-negative SQL OFFSET for 1-based page and limit.
func calcOffset(page, limit int) int {
	if page < 1 {
		page = 1
	}
	if limit < 0 {
		limit = 0
	}
	return (page - 1) * limit
}
