package domain

import (
	"fmt"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// Project sheet diffs, staleness, edit alerts and merge target choice.

// PreflightRefusal builds a 422 Refusal listing all pre-flight violations.
func PreflightRefusal(issues []PreflightIssue) *Refusal {
	if len(issues) == 0 {
		return nil
	}
	lines := make([]string, 0, len(issues))
	for _, iss := range issues {
		lines = append(lines, fmt.Sprintf("- %s: %s -> %s", iss.Field, iss.Message, iss.Suggestion))
	}
	return InvalidInput(
		apiv3.CodeSheetPreflightFailed,
		"The showable part of the sheet failed the pre-flight check:\n"+strings.Join(lines, "\n"),
		"Reformulate the flagged fields so the sheet does not name other projects, agents, machines, hosts, IPs, ports, paths, or domains.",
	)
}

// -- Freshness, activity, ZDR & ranking --------------------------------------

// IsSheetStale reports whether a repository sheet is absent or older than 30 days.
func IsSheetStale(modifiedAt, verifiedAt *time.Time, now time.Time, currentVersion int) bool {
	if currentVersion <= 0 {
		return true
	}
	var latest *time.Time
	if modifiedAt != nil {
		t := modifiedAt.UTC()
		latest = &t
	}
	if verifiedAt != nil {
		t := verifiedAt.UTC()
		if latest == nil || t.After(*latest) {
			latest = &t
		}
	}
	if latest == nil {
		return true
	}
	return now.UTC().Sub(*latest) > time.Duration(ProjectStaleDays)*24*time.Hour
}

// IsShowableOutside reports whether a repository sheet is clean and eligible for shared threads.
func IsShowableOutside(currentVersion int, preflightOK bool, title, mark string) bool {
	return currentVersion > 0 && preflightOK && strings.TrimSpace(title) != "" && mark != "to_review"
}

// -- Sheet diff, edit alerts & merge target selection ------------------------

// ComputeSheetDiff returns the field-by-field diff between two sheet versions.
func ComputeSheetDiff(before, after *RepositorySheetVersion) []SheetDiffEntry {
	if before == nil || after == nil {
		return nil
	}
	var diffs []SheetDiffEntry
	cmpStr := func(field, b, a string) {
		if b != a {
			diffs = append(diffs, SheetDiffEntry{Field: field, Before: b, After: a})
		}
	}
	cmpStr("title", before.Title, after.Title)
	cmpStr("mission", before.Mission, after.Mission)
	cmpStr("purpose", before.Purpose, after.Purpose)
	if !equalStringSlices(before.WhatToAsk, after.WhatToAsk) {
		diffs = append(diffs, SheetDiffEntry{Field: "what_to_ask", Before: before.WhatToAsk, After: after.WhatToAsk})
	}
	cmpStr("responsibilities", before.Responsibilities, after.Responsibilities)
	if !equalStringSlices(before.OutOfScope, after.OutOfScope) {
		diffs = append(diffs, SheetDiffEntry{Field: "out_of_scope", Before: before.OutOfScope, After: after.OutOfScope})
	}
	cmpStr("status", before.Status, after.Status)
	bKey, aKey := "", ""
	if before.ProjectKey != nil {
		bKey = strings.TrimSpace(*before.ProjectKey)
	}
	if after.ProjectKey != nil {
		aKey = strings.TrimSpace(*after.ProjectKey)
	}
	if bKey != aKey {
		diffs = append(diffs, SheetDiffEntry{Field: "project_key", Before: before.ProjectKey, After: after.ProjectKey})
	}
	bRefs, aRefs := normalizeDiffReferences(before.References), normalizeDiffReferences(after.References)
	if !equalStringSlices(refKeys(bRefs), refKeys(aRefs)) {
		diffs = append(diffs, SheetDiffEntry{Field: "references", Before: bRefs, After: aRefs})
	}
	return diffs
}

// diffReference is the comparable projection of a sheet reference used in diffs.
type diffReference struct {
	Topic             string `json:"topic"`
	TargetDisplayName string `json:"target_display_name"`
	Note              string `json:"note"`
}

func normalizeDiffReferences(in []ReferenceEntry) []diffReference {
	out := make([]diffReference, 0, len(in))
	for _, r := range in {
		out = append(out, diffReference{Topic: r.Topic, TargetDisplayName: r.TargetDisplayName, Note: r.Note})
	}
	return out
}

func refKeys(in []diffReference) []string {
	out := make([]string, 0, len(in))
	for _, r := range in {
		out = append(out, r.Topic+"\x00"+r.TargetDisplayName+"\x00"+r.Note)
	}
	return out
}

// IsDisputeOverdue reports whether a disputed sheet has had no follow-up for at least
// ProjectDisputeEscalationDays.
func IsDisputeOverdue(mark string, markAt *time.Time, now time.Time) bool {
	if mark != "disputed" || markAt == nil {
		return false
	}
	return now.Sub(*markAt) >= time.Duration(ProjectDisputeEscalationDays)*24*time.Hour
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// DetectEditAlert checks whether a new sheet version should raise an owner review alert.
func DetectEditAlert(prev *RepositorySheetVersion, next RepositorySheetVersion, now time.Time) *RepositoryAlert {
	if prev == nil || next.AuthorKind == "human" {
		return nil
	}
	diff := ComputeSheetDiff(prev, &next)
	if len(diff) == 0 {
		return nil
	}
	baseVer := prev.Version
	newVer := next.Version
	if prev.AuthorKind == "human" && next.AuthorKind == "agent" {
		return &RepositoryAlert{
			RepositoryID: next.RepositoryID,
			Kind:         "human_version_modified",
			BaseVersion:  &baseVer,
			NewVersion:   &newVer,
			ActorLabel:   next.AuthorLabel,
			Reason:       next.Reason,
			Diff:         diff,
			CreatedAt:    now.UTC(),
		}
	}
	if prev.AuthorKind == "agent" && next.AuthorKind == "agent" {
		if prev.AuthorLabel != "" && next.AuthorLabel != "" && !strings.EqualFold(prev.AuthorLabel, next.AuthorLabel) {
			if now.UTC().Sub(prev.CreatedAt.UTC()) <= time.Duration(ProjectConflictWindowHours)*time.Hour {
				return &RepositoryAlert{
					RepositoryID: next.RepositoryID,
					Kind:         "conflicting_edits",
					BaseVersion:  &baseVer,
					NewVersion:   &newVer,
					ActorLabel:   next.AuthorLabel,
					Reason:       next.Reason,
					Diff:         diff,
					CreatedAt:    now.UTC(),
				}
			}
		}
	}
	return nil
}

// ChooseMergeTarget picks (target, source) when merging two repositories.
// A repository with a sheet beats one without; ties break on latest sheet timestamp,
// then updated_at, then lower repository ID.
func ChooseMergeTarget(a Repository, verA *RepositorySheetVersion, b Repository, verB *RepositorySheetVersion) (Repository, Repository) {
	aHas := a.CurrentVersion > 0 && verA != nil
	bHas := b.CurrentVersion > 0 && verB != nil
	if aHas != bHas {
		if aHas {
			return a, b
		}
		return b, a
	}
	if aHas && bHas && !verA.CreatedAt.Equal(verB.CreatedAt) {
		if verA.CreatedAt.After(verB.CreatedAt) {
			return a, b
		}
		return b, a
	}
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		if a.UpdatedAt.After(b.UpdatedAt) {
			return a, b
		}
		return b, a
	}
	if a.ID <= b.ID {
		return a, b
	}
	return b, a
}
