package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"
)

type Config struct {
	BotBranch            string
	MyBranch             string
	BotRemoteURL         string
	TargetRemote         string
	TargetRemoteExplicit bool
	BaseBranch           string
	BaseRepo             string
	FetchOnly            bool
	Worktree             string
	Sign                 bool
}

var cfg Config

var botURL string

var rootCmd = &cobra.Command{
	Use:   "sync-bot [bot-url|ticket]",
	Short: "Sync Chai Bot branch, rewrite author identity, and push to target remote",
	Long: `Sync a Chai Bot branch into your local repository.

The argument can be a bot repository or branch URL, or a ticket reference such as
EDM-1234 or a Jira browse URL. Ticket references require --bot-remote (or an
existing chai-bot-remote) and resolve the branch by its ticket prefix.`,
	Args: cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		cfg.TargetRemoteExplicit = cmd.Flags().Changed("target-remote")
		if err := finalizeConfig(args); err != nil {
			log.Fatal(err)
		}
		syncAndRewrite(cfg)
	},
}

func init() {
	rootCmd.Flags().StringVar(&botURL, "url", "", "Chai Bot GitHub repo, branch URL, ticket, or Jira URL (alternative to positional arg)")
	rootCmd.Flags().StringVarP(&cfg.BotBranch, "bot-branch", "b", "", "Name of the branch created by Chai Bot")
	rootCmd.Flags().StringVarP(&cfg.MyBranch, "my-branch", "m", "", "Name for your local/target branch (defaults to bot-branch)")
	rootCmd.Flags().StringVarP(&cfg.BotRemoteURL, "bot-remote", "r", "", "Git SSH/HTTPS URL for Chai Bot's repository")
	rootCmd.Flags().StringVarP(&cfg.TargetRemote, "target-remote", "t", "", "Remote to push to (auto-detected from parent repo when omitted)")
	rootCmd.Flags().StringVarP(&cfg.BaseBranch, "base", "a", "", "Default branch of the parent repo (auto-detected from bot fork)")
	rootCmd.Flags().BoolVar(&cfg.FetchOnly, "fetch-only", false, "Fetch the bot branch and print its commits and diffstat without rewriting or pushing")
	rootCmd.Flags().StringVar(&cfg.Worktree, "worktree", "", "With --fetch-only, create a detached worktree at the bot tip at this path")
	rootCmd.Flags().BoolVar(&cfg.Sign, "sign", false, "GPG/SSH-sign rewritten commits (git commit -S)")
}

func finalizeConfig(args []string) error {
	rawURL := botURL
	if len(args) > 0 {
		rawURL = args[0]
	}

	if rawURL != "" {
		if ticket := ticketFromArg(rawURL); ticket != "" {
			if cfg.BotBranch == "" {
				if err := resolveTicketReference(&cfg, ticket); err != nil {
					return err
				}
			}
		} else {
			resolved, err := resolveBotURL(rawURL)
			if err != nil {
				return err
			}
			if cfg.BotRemoteURL == "" {
				cfg.BotRemoteURL = resolved.BotRemoteURL
			}
			if cfg.BotBranch == "" {
				cfg.BotBranch = resolved.BotBranch
			}
			if cfg.BaseBranch == "" {
				cfg.BaseBranch = resolved.BaseBranch
			}
			if cfg.BaseRepo == "" {
				cfg.BaseRepo = resolved.BaseRepo
			}
		}
	}

	if cfg.BotRemoteURL == "" || cfg.BotBranch == "" {
		return fmt.Errorf("provide a bot URL or ticket, or both --bot-remote and --bot-branch")
	}
	if cfg.Worktree != "" && !cfg.FetchOnly {
		return fmt.Errorf("--worktree requires --fetch-only")
	}
	if cfg.BaseBranch == "" {
		cfg.BaseBranch = "main"
	}
	if cfg.MyBranch == "" {
		cfg.MyBranch = cfg.BotBranch
	}
	if err := resolveParentRepo(&cfg); err != nil {
		return err
	}
	if cfg.BaseBranch == "" {
		cfg.BaseBranch = "main"
	}

	fmt.Printf("Bot remote: %s\n", cfg.BotRemoteURL)
	fmt.Printf("Bot branch: %s\n", cfg.BotBranch)
	if cfg.BaseRepo != "" {
		fmt.Printf("Parent repo: %s (default branch: %s)\n", cfg.BaseRepo, cfg.BaseBranch)
	} else {
		fmt.Printf("Base branch: %s\n", cfg.BaseBranch)
	}
	return nil
}

func resolveTicketReference(cfg *Config, ticket string) error {
	if cfg.BotRemoteURL == "" {
		cfg.BotRemoteURL = existingBotRemoteURL()
	}
	if cfg.BotRemoteURL == "" {
		return fmt.Errorf("%q is a ticket reference; pass the bot repository URL or --bot-remote so the branch can be resolved", ticket)
	}

	branches, err := listRemoteBranches(cfg.BotRemoteURL)
	if err != nil {
		return fmt.Errorf("failed to list branches on %s: %w", cfg.BotRemoteURL, err)
	}

	branch, err := selectBranchByTicket(branches, ticket)
	if err != nil {
		return fmt.Errorf("%s: %w", cfg.BotRemoteURL, err)
	}

	cfg.BotBranch = branch
	return nil
}

func existingBotRemoteURL() string {
	remotes, err := runCmd("git", "remote")
	if err != nil {
		return ""
	}
	for _, name := range strings.Split(remotes, "\n") {
		if strings.TrimSpace(name) != defaultBotRemoteName {
			continue
		}
		url, err := runCmd("git", "remote", "get-url", defaultBotRemoteName)
		if err == nil {
			return url
		}
	}
	return ""
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func runCmd(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("command '%s %s' failed: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func syncAndRewrite(cfg Config) {
	botRemoteName, err := ensureBotRemote(cfg.BotRemoteURL)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Fetching branch '%s' from '%s'...\n", cfg.BotBranch, botRemoteName)
	if _, err := runCmd("git", "fetch", botRemoteName, cfg.BotBranch); err != nil {
		hint := fetchHint(cfg)
		if hint != "" {
			log.Fatalf("Failed to fetch branch %q: %v\n%s", cfg.BotBranch, err, hint)
		}
		log.Fatalf("Failed to fetch branch %q: %v", cfg.BotBranch, err)
	}

	botRef := remoteRef(botRemoteName, cfg.BotBranch)

	if cfg.FetchOnly {
		printReview(cfg, botRef)
		return
	}

	ensureCleanGitState()

	baseRemote, err := resolveBaseRemote(cfg)
	if err != nil {
		log.Fatal(err)
	}

	stackView := loadStackViewOptional(baseRemote, botRef, cfg.BaseBranch)

	fmt.Printf("Checking out branch '%s'...\n", cfg.MyBranch)
	if _, err := runCmd("git", "checkout", "-B", cfg.MyBranch, botRef); err != nil {
		log.Fatalf("Failed to checkout branch: %v", err)
	}
	if _, err := runCmd("git", "reset", "--hard", botRef); err != nil {
		log.Fatalf("Failed to reset branch to bot remote: %v", err)
	}

	// 4. Rebase onto the branch the bot forked from
	rebaseExec := "git commit --amend --reset-author --no-edit"
	if cfg.Sign {
		rebaseExec += " -S"
	}

	baseBranch, forkPoint, err := rebaseBotOntoBase(baseRemote, cfg.BaseBranch, botRef, rebaseExec, stackView)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Rebased onto %s/%s (forked at %s)\n", baseRemote, baseBranch, forkPoint)

	stackLayer, onStack := findStackLayer(stackView, baseBranch)
	if !onStack && baseBranch != cfg.BaseBranch {
		onStack = true
		stackLayer = stackBranch{Name: baseBranch}
	}
	targetRemote, err := resolvePushRemote(cfg, baseRemote, onStack, stackLayer)
	if err != nil {
		log.Fatal(err)
	}
	if targetRemote == botRemoteName {
		log.Fatalf("Refusing to push rewritten history back to the bot remote %q; pass --target-remote", targetRemote)
	}

	if onStack {
		fmt.Printf("Detected gh stack layer: %s (remote: %s)\n", stackLayer.Name, targetRemote)
	} else {
		fmt.Printf("Single-branch mode (remote: %s)\n", targetRemote)
	}

	// 5. Push to target remote
	fmt.Printf("Pushing '%s' to remote '%s'...\n", cfg.MyBranch, targetRemote)
	if _, err := runCmd("git", "push", "-u", targetRemote, cfg.MyBranch, "--force-with-lease"); err != nil {
		log.Fatalf("Failed to push branch: %v", err)
	}

	// 6. Adopt into gh stack when the bot branch forked from a stack layer
	if onStack {
		fmt.Printf("\nAdding '%s' on top of stack layer %s...\n", cfg.MyBranch, stackLayer.Name)
		if err := adoptAndSubmitStack(targetRemote, stackLayer.Name, cfg.MyBranch); err != nil {
			log.Fatalf("Failed to update gh stack: %v", err)
		}
		fmt.Println("Successfully added and submitted stacked PR!")
	}

	fmt.Println("\nOperation completed successfully.")
}

func printReview(cfg Config, botRef string) {
	baseRemote, err := resolveBaseRemote(cfg)
	if err != nil {
		log.Fatal(err)
	}

	baseRef := remoteRef(baseRemote, cfg.BaseBranch)
	if _, err := runCmd("git", "rev-parse", "--verify", baseRef); err != nil {
		fmt.Printf("Fetching base branch '%s' from '%s'...\n", cfg.BaseBranch, baseRemote)
		if _, err := runCmd("git", "fetch", baseRemote, cfg.BaseBranch); err != nil {
			log.Fatalf("Failed to fetch base branch: %v", err)
		}
	}

	mergeBase, err := runCmd("git", "merge-base", baseRef, botRef)
	if err != nil {
		log.Fatalf("Failed to find merge base between %s and %s: %v", baseRef, botRef, err)
	}
	head, _ := runCmd("git", "rev-parse", "--short", botRef)
	subject, _ := runCmd("git", "log", "-1", "--format=%s", botRef)
	count, _ := runCmd("git", "rev-list", "--count", mergeBase+".."+botRef)

	fmt.Printf("\nBot branch: %s (%s)\n", botRef, head)
	fmt.Printf("Review base: %s (merge base %s)\n", baseRef, shortSHA(mergeBase))
	fmt.Printf("Commits on top of base: %s\n\n", count)
	fmt.Printf("%s\n\n", subject)

	if logOut, err := runCmd("git", "log", "--oneline", "--decorate", "--graph", mergeBase+".."+botRef); err == nil && logOut != "" {
		fmt.Println(logOut)
		fmt.Println()
	}
	if statOut, err := runCmd("git", "diff", "--stat", mergeBase+".."+botRef); err == nil && statOut != "" {
		fmt.Println(statOut)
		fmt.Println()
	}

	fmt.Println("Inspect further with:")
	fmt.Printf("  git log -p %s..%s\n", mergeBase, botRef)
	fmt.Printf("  git diff %s...%s\n", baseRef, botRef)

	if cfg.Worktree != "" {
		createReviewWorktree(cfg.Worktree, botRef)
	}
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func createReviewWorktree(path, ref string) {
	if _, err := os.Stat(path); err == nil {
		log.Fatalf("Worktree path %q already exists", path)
	}
	if _, err := runCmd("git", "worktree", "add", "--detach", path, ref); err != nil {
		log.Fatalf("Failed to create worktree at %q: %v", path, err)
	}
	fmt.Printf("\nCreated detached worktree at %s (HEAD: %s)\n", path, ref)
}

func fetchHint(cfg Config) string {
	branches, err := listRemoteBranches(cfg.BotRemoteURL)
	if err != nil {
		return ""
	}

	if ticket := ticketFromBranch(cfg.BotBranch); ticket != "" {
		if candidates := listTicketCandidates(branches, ticket, 10); len(candidates) > 0 {
			return fmt.Sprintf("Branches for %s: %s", ticketPrefix(ticket), strings.Join(candidates, ", "))
		}
	}

	lower := strings.ToLower(cfg.BotBranch)
	var similar []string
	for _, branch := range branches {
		branchLower := strings.ToLower(branch)
		if strings.Contains(branchLower, lower) || strings.Contains(lower, branchLower) {
			similar = append(similar, branch)
			if len(similar) == 10 {
				break
			}
		}
	}
	if len(similar) > 0 {
		return "Closest branches: " + strings.Join(similar, ", ")
	}

	return ""
}
