package domain

import "testing"

func TestCheckStarterLaunch(t *testing.T) {
	ok := StarterLaunchRequest{FromInterface: true, NewThread: true, GuideActive: true}
	if ref := CheckStarterLaunch(ok); ref != nil {
		t.Fatalf("a newcomer's first question is refused: %+v", ref)
	}
	cases := map[string]StarterLaunchRequest{
		"from an agent session":   {NewThread: true, GuideActive: true},
		"with a repository":       {FromInterface: true, NewThread: true, GuideActive: true, Repo: "r"},
		"with a folder":           {FromInterface: true, NewThread: true, GuideActive: true, CWD: "/x"},
		"in an existing thread":   {FromInterface: true, NewThread: true, GuideActive: true, ThreadID: 4},
		"without a new thread":    {FromInterface: true, GuideActive: true},
		"after the guide is over": {FromInterface: true, NewThread: true},
	}
	for name, req := range cases {
		if ref := CheckStarterLaunch(req); ref == nil || ref.Why == "" || ref.WhatToDo == "" {
			t.Errorf("%s: want a refusal with why and what to do, got %+v", name, ref)
		}
	}
}

func TestInstallationOffersStarterReadsTheDeclaration(t *testing.T) {
	yes := []byte(`{"present":{"agora/host.session.spawn":{"via":"x","modes":["starter"]}}}`)
	if !InstallationOffersStarter(yes) {
		t.Fatal("a declared starter mode is not read")
	}
	for name, caps := range map[string]string{
		"no modes":       `{"present":{"agora/host.session.spawn":{"via":"x"}}}`,
		"other mode":     `{"present":{"agora/host.session.spawn":{"modes":["pid"]}}}`,
		"other capacity": `{"present":{"agora/session.terminate":{"modes":["starter"]}}}`,
		"missing launch": `{"missing":{"agora/host.session.spawn":"tool_to_confirm"}}`,
		"not json":       `nope`,
		"empty":          ``,
	} {
		if InstallationOffersStarter([]byte(caps)) {
			t.Errorf("%s: starter offered", name)
		}
	}
}

func TestStarterUnavailableRefusalCarriesItsData(t *testing.T) {
	ref := StarterUnavailableRefusal("laptop", "some-tool")
	if string(ref.Code) != "starter_unavailable" || ref.Details["machine"] != "laptop" || ref.Details["tool"] != "some-tool" {
		t.Fatalf("refusal = %+v", ref)
	}
}
