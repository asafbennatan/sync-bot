package main

import (
	"fmt"
	"regexp"
	"strings"
)

var branchTicketRE = regexp.MustCompile(`^([A-Z]+-\d+)`)
var commitTicketRE = regexp.MustCompile(`^([A-Z]+-\d+):`)
var ticketArgRE = regexp.MustCompile(`^([A-Z]+-\d+)$`)
var jiraTicketRE = regexp.MustCompile(`/browse/([A-Z]+-\d+)`)

func detectBotBase(baseRemote, defaultBranch, botRef string, stackView stackView) (string, string, error) {
	botTipParent, err := runCmd("git", "rev-parse", botRef+"^")
	if err != nil {
		return "", "", fmt.Errorf("failed to resolve bot branch parent: %w", err)
	}

	newCommitCount, err := runCmd("git", "rev-list", "--count", botTipParent+".."+botRef)
	if err != nil {
		return "", "", fmt.Errorf("failed to count bot commits: %w", err)
	}
	if newCommitCount == "0" {
		return "", "", fmt.Errorf("bot branch has no commits to sync")
	}

	mainRef, err := resolveRebaseTarget(baseRemote, defaultBranch)
	if err != nil {
		return "", "", err
	}

	mainOnlyCount, err := runCmd("git", "rev-list", "--count", mainRef+".."+botRef)
	if err != nil {
		return "", "", err
	}

	if newCommitCount == mainOnlyCount {
		return defaultBranch, botTipParent, nil
	}

	parentSubject, err := runCmd("git", "log", "-1", "--format=%s", botTipParent)
	if err != nil {
		return "", "", err
	}
	parentTicket := ticketFromCommit(parentSubject)

	for i := len(stackView.Branches) - 1; i >= 0; i-- {
		layer := stackView.Branches[i]
		if parentTicket == "" || parentTicket != ticketFromBranch(layer.Name) {
			continue
		}
		return layer.Name, botTipParent, nil
	}

	if parentTicket != "" {
		if branch := findBranchByTicket(baseRemote, parentTicket); branch != "" {
			return branch, botTipParent, nil
		}
	}

	forkPoint, err := botForkPointForLayer(mainRef, botRef)
	if err != nil {
		return "", "", err
	}

	return defaultBranch, forkPoint, nil
}

func botForkPointForLayer(layerRef, botRef string) (string, error) {
	firstNew, err := runCmd("git", "rev-list", "--reverse", layerRef+".."+botRef)
	if err != nil {
		return "", fmt.Errorf("failed to list bot commits on top of %q: %w", layerRef, err)
	}

	lines := strings.Split(strings.TrimSpace(firstNew), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return "", fmt.Errorf("no commits on bot branch above %q", layerRef)
	}

	forkPoint, err := runCmd("git", "rev-parse", lines[0]+"^")
	if err != nil {
		return "", fmt.Errorf("failed to resolve fork point for bot branch: %w", err)
	}

	return forkPoint, nil
}

func ticketFromBranch(name string) string {
	match := branchTicketRE.FindStringSubmatch(name)
	if len(match) < 2 {
		return ""
	}
	return match[1]
}

func ticketFromCommit(subject string) string {
	match := commitTicketRE.FindStringSubmatch(subject)
	if len(match) < 2 {
		return ""
	}
	return match[1]
}

func findBranchByTicket(remote, ticket string) string {
	if ticket == "" {
		return ""
	}

	prefix := remote + "/"
	refs, err := runCmd("git", "for-each-ref", fmt.Sprintf("refs/remotes/%s/", remote), "--format=%(refname:short)")
	if err != nil {
		return ""
	}

	for _, ref := range strings.Split(refs, "\n") {
		ref = strings.TrimSpace(ref)
		if ref == "" || !strings.HasPrefix(ref, prefix) {
			continue
		}
		branch := strings.TrimPrefix(ref, prefix)
		if ticketFromBranch(branch) == ticket {
			return branch
		}
	}

	return ""
}

func inferStackBaseBranch(baseRemote, botRef, defaultBranch string) string {
	botTipParent, err := runCmd("git", "rev-parse", botRef+"^")
	if err != nil {
		return ""
	}

	parentSubject, err := runCmd("git", "log", "-1", "--format=%s", botTipParent)
	if err != nil {
		return ""
	}

	parentTicket := ticketFromCommit(parentSubject)
	if branch := findBranchByTicket(baseRemote, parentTicket); branch != "" {
		return branch
	}

	return ""
}

func rebaseBotOntoBase(baseRemote, defaultBranch, botRef, rebaseExec string, stackView stackView) (string, string, error) {
	baseBranch, forkPoint, err := detectBotBase(baseRemote, defaultBranch, botRef, stackView)
	if err != nil {
		return "", "", err
	}

	onto, err := resolveRebaseTarget(baseRemote, baseBranch)
	if err != nil {
		return "", "", err
	}

	if _, err := runCmd("git", "rebase", "--onto", onto, forkPoint, "--exec", rebaseExec); err != nil {
		return "", "", fmt.Errorf("failed to rewrite commit authors during rebase: %w", err)
	}

	return baseBranch, forkPoint, nil
}

func ticketFromArg(raw string) string {
	raw = strings.TrimSpace(raw)
	if match := ticketArgRE.FindStringSubmatch(raw); len(match) == 2 {
		return match[1]
	}
	if match := jiraTicketRE.FindStringSubmatch(raw); len(match) == 2 {
		return match[1]
	}
	return ""
}

func filterBranchesByTicket(branches []string, ticket string) []string {
	var matches []string
	for _, branch := range branches {
		if ticketFromBranch(branch) == ticket {
			matches = append(matches, branch)
		}
	}
	return matches
}

func selectBranchByTicket(branches []string, ticket string) (string, error) {
	matches := filterBranchesByTicket(branches, ticket)
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		if candidates := listTicketCandidates(branches, ticket, 10); len(candidates) > 0 {
			return "", fmt.Errorf("no branch matches %s; existing %s branches: %s", ticket, ticketPrefix(ticket), strings.Join(candidates, ", "))
		}
		return "", fmt.Errorf("no branch matches %s; the bot has not published that branch yet", ticket)
	default:
		return "", fmt.Errorf("%s matches multiple branches: %s; pass --bot-branch to choose", ticket, strings.Join(matches, ", "))
	}
}

func listTicketCandidates(branches []string, ticket string, limit int) []string {
	prefix := ticketPrefix(ticket) + "-"
	var candidates []string
	for _, branch := range branches {
		if strings.HasPrefix(branch, prefix) && ticketFromBranch(branch) != ticket {
			candidates = append(candidates, branch)
			if len(candidates) == limit {
				break
			}
		}
	}
	return candidates
}

func ticketPrefix(ticket string) string {
	if idx := strings.Index(ticket, "-"); idx > 0 {
		return ticket[:idx]
	}
	return ticket
}
