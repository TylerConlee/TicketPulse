package services

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDocsLinksExist fails when the app links to a page of the docs site that
// isn't in docs/. Settings pages link to their setup guides, so a renamed or
// missing guide must break the build, not the link.
func TestDocsLinksExist(t *testing.T) {
	root := ".."
	literal := regexp.MustCompile(`tylerconlee\.github\.io/TicketPulse/([A-Za-z0-9_/.-]*)`)
	viaConst := regexp.MustCompile(`DocsBaseURL\s*\+\s*"([A-Za-z0-9_/.-]*)`)

	var checked int
	for _, dir := range []string{"templates", "handlers", "services", "models"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(path, "_test.go") {
				return err
			}
			if !strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".html") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, re := range []*regexp.Regexp{literal, viaConst} {
				for _, m := range re.FindAllStringSubmatch(string(b), -1) {
					checked++
					assert.True(t, docsPageExists(filepath.Join(root, "docs"), m[1]),
						"%s links to docs page %q, which has no file in docs/", path, m[1])
				}
			}
			return nil
		})
		require.NoError(t, err)
	}
	assert.Greater(t, checked, 3, "expected the settings pages to link to their guides")
	assert.False(t, docsPageExists(filepath.Join(root, "docs"), "setup/not-a-guide/"))
	assert.True(t, docsPageExists(filepath.Join(root, "docs"), ""))
}

// docsPageExists maps a site path ("setup/zendesk/") to docs/setup/zendesk.md
// or docs/setup/zendesk/index.md.
func docsPageExists(docs, page string) bool {
	page = strings.Trim(page, "/")
	if page == "" {
		page = "index"
	}
	if strings.HasSuffix(page, ".html") {
		page = strings.TrimSuffix(page, ".html")
	}
	for _, p := range []string{page + ".md", filepath.Join(page, "index.md")} {
		if _, err := os.Stat(filepath.Join(docs, p)); err == nil {
			return true
		}
	}
	return false
}
