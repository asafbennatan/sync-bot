package main

import (
	"strings"
	"testing"
)

func TestTicketFromBranch(t *testing.T) {
	if ticketFromBranch("EDM-5225-e2e-os-delta-hold") != "EDM-5225" {
		t.Fatal("unexpected ticket from branch")
	}
}

func TestTicketFromCommit(t *testing.T) {
	if ticketFromCommit("EDM-5225: Stall on pair counts") != "EDM-5225" {
		t.Fatal("unexpected ticket from commit")
	}
}

func TestTicketFromArg(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "EDM-6590", want: "EDM-6590"},
		{in: "  EDM-6590  ", want: "EDM-6590"},
		{in: "https://redhat.atlassian.net/browse/EDM-6590", want: "EDM-6590"},
		{in: "https://redhat.atlassian.net/browse/EDM-6590?atlOrigin=abc", want: "EDM-6590"},
		{in: "EDM-6590-capsule-authentication", want: ""},
		{in: "https://github.com/redhat-chai-bot/flightctl_flightctl/tree/EDM-6590-x", want: ""},
		{in: "", want: ""},
	}

	for _, tc := range tests {
		if got := ticketFromArg(tc.in); got != tc.want {
			t.Fatalf("ticketFromArg(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSelectBranchByTicket(t *testing.T) {
	branches := []string{
		"main",
		"EDM-5225-e2e-os-delta-hold",
		"EDM-6000-firmware-parser",
		"EDM-6590-capsule-authentication",
		"EDM-6590-other-work",
	}

	got, err := selectBranchByTicket(branches, "EDM-5225")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "EDM-5225-e2e-os-delta-hold" {
		t.Fatalf("got %q, want EDM-5225-e2e-os-delta-hold", got)
	}

	if _, err := selectBranchByTicket(branches, "EDM-6590"); err == nil || !strings.Contains(err.Error(), "multiple branches") {
		t.Fatalf("expected a multiple-branch error, got: %v", err)
	}

	if _, err := selectBranchByTicket(branches, "EDM-7000"); err == nil || !strings.Contains(err.Error(), "EDM-6000-firmware-parser") {
		t.Fatalf("expected an error listing same-project candidates, got: %v", err)
	}

	if _, err := selectBranchByTicket([]string{"main"}, "EDM-7000"); err == nil || !strings.Contains(err.Error(), "has not published") {
		t.Fatalf("expected an unpublished-branch error, got: %v", err)
	}
}

func TestListTicketCandidates(t *testing.T) {
	branches := []string{"EDM-6590-a", "EDM-6590-b", "EDM-7000-c", "OTHER-1-d"}

	candidates := listTicketCandidates(branches, "EDM-8000", 10)
	if len(candidates) != 3 {
		t.Fatalf("expected the other EDM branches, got %v", candidates)
	}

	candidates = listTicketCandidates(branches, "EDM-8000", 1)
	if len(candidates) != 1 || candidates[0] != "EDM-6590-a" {
		t.Fatalf("unexpected candidates: %v", candidates)
	}

	if candidates := listTicketCandidates(branches, "OTHER-2-x", 10); len(candidates) != 1 || candidates[0] != "OTHER-1-d" {
		t.Fatalf("unexpected candidates: %v", candidates)
	}

	if candidates := listTicketCandidates(branches, "ABC-1-x", 10); len(candidates) != 0 {
		t.Fatalf("expected no candidates, got %v", candidates)
	}
}
