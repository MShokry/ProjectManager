package core

import (
	"encoding/json"
	"fmt"
	"strings"
)

// IgnoredKey is the setting that holds the subfolders of a project's documents
// folder that are not read, as a JSON list of slash separated relative paths.
func IgnoredKey(project int64) string { return fmt.Sprintf("project:%d:ignored", project) }

// IgnoredFolders reads that setting. A bad or empty value ignores nothing.
func IgnoredFolders(value string) []string {
	var out []string
	if json.Unmarshal([]byte(value), &out) != nil {
		return nil
	}
	return out
}

// UnderFolder reports whether rel is one of the folders or lies inside one.
func UnderFolder(rel string, folders []string) bool {
	for _, f := range folders {
		if rel == f || strings.HasPrefix(rel, f+"/") {
			return true
		}
	}
	return false
}
