package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// gridSetting is a model at one setting, as a shipped file gives it.
type gridSetting struct {
	file, model, setting, level string
}

var gridVersionToken = regexp.MustCompile(`-v?\d+(?:-\d+)*(?:-|$)`)

// gridFamilyOf names a model without its version, and the effort it is given in a file:
// in the effort field, or as the last word of its name; "" when the file says none.
func gridFamilyOf(l ModelFileLine) (family, setting string) {
	id := strings.ReplaceAll(normalizeModelID(l.Model), versionMark, "0")
	for gridVersionToken.MatchString(id) {
		id = gridVersionToken.ReplaceAllStringFunc(id, func(m string) string {
			if strings.HasSuffix(m, "-") {
				return "-"
			}
			return ""
		})
	}
	setting = l.Effort
	if cut := strings.LastIndexByte(id, '-'); setting == "" && cut >= 0 && effortOrder[id[cut+1:]] > 0 {
		setting = id[cut+1:]
		id = id[:cut]
	}
	return id, setting
}

// A model at a setting has the same level in every shipped file, whether the setting is in
// its name or in its effort. A line that names no setting is the model at the lightest one
// another file gives it.
func TestShippedFilesGiveOneModelOneLevel(t *testing.T) {
	families := make(map[string][]gridSetting)
	for _, f := range shippedFiles {
		file := f.gridKey()
		for _, l := range f.file.Models {
			family, setting := gridFamilyOf(l)
			families[family] = append(families[family], gridSetting{file, l.Model, setting, l.Level})
		}
	}
	var diffs []string
	for family, lines := range families {
		for i, a := range lines {
			for _, b := range lines[i+1:] {
				if a.level == b.level || !sameGridSetting(a, b, lines) {
					continue
				}
				diffs = append(diffs, fmt.Sprintf("%s: %s %s is %s, %s %s is %s", family, a.file, a.model, a.level, b.file, b.model, b.level))
			}
		}
	}
	sort.Strings(diffs)
	for _, d := range diffs {
		t.Error(d)
	}
}

// sameGridSetting reports whether two lines give a model the same setting; one without a
// setting is at the lightest one that the file of the other gives.
func sameGridSetting(a, b gridSetting, all []gridSetting) bool {
	if a.setting == b.setting {
		return true
	}
	if a.setting == "" && a.file != b.file {
		return b.setting == lightestGridSetting(all, b.file)
	}
	if b.setting == "" && a.file != b.file {
		return a.setting == lightestGridSetting(all, a.file)
	}
	return false
}

func lightestGridSetting(all []gridSetting, file string) string {
	lightest := ""
	for _, s := range all {
		if s.file == file && s.setting != "" && (lightest == "" || effortOrder[s.setting] < effortOrder[lightest]) {
			lightest = s.setting
		}
	}
	return lightest
}
