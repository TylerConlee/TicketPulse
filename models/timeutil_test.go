package models

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDBTimeIsUTC(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	require.NoError(t, err)
	local := time.Date(2026, 12, 14, 9, 30, 0, 0, la)
	assert.Equal(t, "2026-12-14 17:30:00", DBTime(local))
	assert.Equal(t, time.UTC, Now().Location())
}

func TestParseDBTimeLayouts(t *testing.T) {
	want := time.Date(2026, 12, 14, 17, 30, 0, 0, time.UTC)
	for _, s := range []string{
		"2026-12-14 17:30:00",
		"2026-12-14T17:30:00Z",
		"2026-12-14 09:30:00-08:00",
		"2026-12-14 17:30:00+00:00",
		"2026-12-14T09:30:00-08:00",
	} {
		got, err := ParseDBTime(s)
		require.NoError(t, err, s)
		assert.True(t, want.Equal(got), "%s parsed as %s", s, got)
	}
	_, err := ParseDBTime("yesterday")
	assert.Error(t, err)
}

func TestDayBounds(t *testing.T) {
	la, _ := time.LoadLocation("America/Los_Angeles")
	kolkata, _ := time.LoadLocation("Asia/Kolkata")

	start, end, err := DayBounds("2026-12-14", la)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-14 08:00:00", start)
	assert.Equal(t, "2026-12-15 08:00:00", end)

	// Half-hour offset.
	start, end, err = DayBounds("2026-12-14", kolkata)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-13 18:30:00", start)
	assert.Equal(t, "2026-12-14 18:30:00", end)

	// Daylight-saving start in the US: a 23-hour day.
	start, end, err = DayBounds("2026-03-08", la)
	require.NoError(t, err)
	assert.Equal(t, "2026-03-08 08:00:00", start)
	assert.Equal(t, "2026-03-09 07:00:00", end)

	_, _, err = DayBounds("14/12/2026", la)
	assert.Error(t, err)
}

func TestFormatInZone(t *testing.T) {
	la, _ := time.LoadLocation("America/Los_Angeles")
	assert.Equal(t, "2026-12-14 09:30 PST", FormatInZone("2026-12-14 17:30:00", la))
	assert.Equal(t, "2026-12-14 17:30 UTC", FormatInZone("2026-12-14T17:30:00Z", nil))
	assert.Equal(t, "", FormatInZone("", la))
	assert.Equal(t, "not a time", FormatInZone("not a time", la))
}

// TestNoLocalTimeFormatting keeps server-local times out of stored values and
// messages: times must come from models.Now() (UTC) or be converted with
// .In(loc) for display. time.Now().Format(...) is the pattern that caused alert
// timestamps to be written in the server's zone.
func TestNoLocalTimeFormatting(t *testing.T) {
	root := ".."
	var offenders []string
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "docs", "site", "static", "templates":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Format" {
				return true
			}
			// Matches time.Now().Format(...) and time.Now().AddDate(...).Format(...).
			if isTimeNowChain(sel.X) {
				offenders = append(offenders, fset.Position(call.Pos()).String())
			}
			return true
		})
		return nil
	})
	require.NoError(t, err)
	assert.Empty(t, offenders, "use models.Now() or .In(loc) before Format; server-local formatting found at: %v", offenders)
}

func isTimeNowChain(e ast.Expr) bool {
	for {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "time" && sel.Sel.Name == "Now" {
			return true
		}
		if sel.Sel.Name == "UTC" || sel.Sel.Name == "In" {
			return false // explicitly converted
		}
		e = sel.X
	}
}
