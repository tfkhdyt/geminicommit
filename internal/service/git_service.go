package service

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/huh/spinner"
	"github.com/fatih/color"
)

type GitService struct{}

func NewGitService() *GitService {
	return &GitService{}
}

func (g *GitService) VerifyGitInstallation() error {
	if err := exec.Command("git", "--version").Run(); err != nil {
		return fmt.Errorf("git is not installed. %v", err)
	}

	return nil
}

func (g *GitService) VerifyGitRepository() error {
	if err := exec.Command("git", "rev-parse", "--show-toplevel").Run(); err != nil {
		return fmt.Errorf(
			"the current directory must be a git repository. %v",
			err,
		)
	}

	return nil
}

func (g *GitService) StageAll() error {
	if err := exec.Command("git", "add", "--all").Run(); err != nil {
		return fmt.Errorf("failed to update tracked files. %v", err)
	}

	return nil
}

func (g *GitService) DetectDiffChanges() ([]string, string, error) {
	diff, err := exec.Command("git", "diff", "--cached").Output()
	if err != nil {
		fmt.Println("Error:", err)
		return nil, "", err
	}

	files := parseDiffFileNames(string(diff))
	if len(files) == 0 {
		return nil, "", fmt.Errorf("nothing to be analyze")
	}

	return files, string(diff), nil
}

// parseDiffFileNames extracts the changed file names from a unified diff.
func parseDiffFileNames(diff string) []string {
	var files []string
	for _, line := range strings.Split(diff, "\n") {
		header, ok := strings.CutPrefix(line, "diff --git ")
		if !ok {
			continue
		}
		oldPath, newPath, ok := splitDiffHeaderPaths(header)
		if !ok {
			continue
		}
		name := newPath
		if name == "" || name == os.DevNull {
			name = oldPath
		}
		name = strings.TrimPrefix(name, "a/")
		name = strings.TrimPrefix(name, "b/")
		if name != "" {
			files = append(files, name)
		}
	}
	return files
}

// splitDiffHeaderPaths splits an `a/path b/path` header into its two paths.
// Git quotes a path when it contains unusual characters.
func splitDiffHeaderPaths(header string) (string, string, bool) {
	if strings.HasPrefix(header, `"`) {
		oldPath, rest, ok := cutQuotedPath(header)
		if !ok {
			return "", "", false
		}
		newPath, _, ok := cutQuotedPath(strings.TrimPrefix(rest, " "))
		if !ok {
			return "", "", false
		}
		return oldPath, newPath, true
	}

	// Git does not quote spaces, so prefer the split where both sides match.
	for idx := range len(header) {
		if header[idx] != ' ' {
			continue
		}
		oldPath, newPath := header[:idx], header[idx+1:]
		if strings.TrimPrefix(oldPath, "a/") == strings.TrimPrefix(newPath, "b/") {
			return oldPath, newPath, true
		}
	}
	if idx := strings.Index(header, " "); idx != -1 {
		return header[:idx], header[idx+1:], true
	}
	return "", "", false
}

// cutQuotedPath reads one quoted path from the start of s.
func cutQuotedPath(s string) (string, string, bool) {
	for end := 1; end < len(s); end++ {
		switch s[end] {
		case '\\':
			end++
		case '"':
			unquoted, err := strconv.Unquote(s[:end+1])
			if err != nil {
				return "", "", false
			}
			return unquoted, s[end+1:], true
		}
	}
	return "", "", false
}

// GetAllChangesWithStatus returns all changed files along with their git status
func (g *GitService) GetAllChangesWithStatus() ([]string, map[string]string, error) {
	// Get all changed files (including untracked, modified, deleted, etc.)
	cmd := exec.Command("git", "status", "--porcelain", "--untracked-files=all")
	output, err := cmd.Output()
	if err != nil {
		fmt.Println("Error getting all changes:", err)
		return nil, nil, err
	}

	return g.parseGitPorcelain(output)
}

// parseGitPorcelain parses git status --porcelain output and returns files and their status
func (g *GitService) parseGitPorcelain(output []byte) ([]string, map[string]string, error) {
	outputStr := strings.TrimSpace(string(output))
	if outputStr == "" {
		return []string{}, map[string]string{}, nil
	}

	// Parse the git status output to get filenames and their status
	lines := strings.Split(outputStr, "\n")
	var files []string
	fileStatus := make(map[string]string)

	for _, line := range lines {
		if line != "" {
			// The git status --porcelain format has status followed by space and filename
			// Examples: "M file", "?? file", "MM file", " A file"
			line = strings.TrimSpace(line)
			if len(line) > 2 { // At least "X " + filename
				// Extract status (first 2 characters)
				status := line[:2]
				// Find the first space after the status and extract filename
				spaceIndex := strings.Index(line, " ")
				if spaceIndex != -1 && spaceIndex < len(line)-1 {
					// Extract filename after the first space
					filename := strings.TrimSpace(line[spaceIndex+1:])
					if filename != "" {
						files = append(files, filename)
						fileStatus[filename] = status
					}
				} else if len(line) > 2 {
					// Fallback: if no space found, take everything after the first 3 characters
					filename := strings.TrimSpace(line[2:])
					if filename != "" {
						files = append(files, filename)
						fileStatus[filename] = status
					}
				}
			}
		}
	}

	return files, fileStatus, nil
}

// maxUntrackedFileSize is the largest untracked file that is sent to the model.
const maxUntrackedFileSize = 1 << 20 // 1 MiB

// GetDiffWithUntracked generates a diff that includes both tracked and untracked files
func (g *GitService) GetDiffWithUntracked(files []string, fileStatus map[string]string) (string, error) {
	var diffParts []string

	// Get diff for tracked files
	diffOutput, err := exec.Command("git", "diff").Output()
	if err != nil {
		return "", fmt.Errorf("failed to get tracked files diff: %v", err)
	}
	if trackedDiff := strings.TrimSpace(string(diffOutput)); trackedDiff != "" {
		diffParts = append(diffParts, trackedDiff)
	}

	for _, file := range files {
		if fileStatus[file] != "??" { // "??" means untracked file
			continue
		}
		if part, ok := untrackedFileDiff(file); ok {
			diffParts = append(diffParts, part)
		}
	}

	return strings.Join(diffParts, "\n\n"), nil
}

// untrackedFileDiff builds a new-file diff for one untracked file without
// starting a git process. It returns false for files that are missing,
// too large, or binary.
func untrackedFileDiff(file string) (string, bool) {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxUntrackedFileSize {
		return "", false
	}
	content, err := os.ReadFile(file)
	if err != nil || isBinary(content) {
		return "", false
	}

	lines := strings.Split(string(content), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", file, file)
	b.WriteString("new file mode 100644\n")
	b.WriteString("--- /dev/null\n")
	fmt.Fprintf(&b, "+++ b/%s\n", file)
	if len(lines) > 0 {
		fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(lines))
		for _, line := range lines {
			b.WriteString("+")
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	return b.String(), true
}

func isBinary(content []byte) bool {
	if len(content) > 8000 {
		content = content[:8000]
	}
	return bytes.IndexByte(content, 0) != -1
}

func (g *GitService) PushChanges(quiet *bool) error {
	cmd := exec.Command("git", "push")
	if !*quiet {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to push changes. %v", err)
	}

	return nil
}

// issueBranchPatterns are the branch name patterns used to detect an issue.
// They are compiled once at startup.
var issueBranchPatterns = []struct {
	re    *regexp.Regexp
	upper bool
}{
	{regexp.MustCompile(`(?i)([A-Z]+-\d+)`), true}, // GEN-123, ELI-1220
	{regexp.MustCompile(`#(\d+)`), false},          // #123
	{regexp.MustCompile(`(\d+)-`), false},          // 123-feature
	{regexp.MustCompile(`-(\d+)-`), false},         // feature-123-description
	{regexp.MustCompile(`issue-(\d+)`), false},     // issue-123
	{regexp.MustCompile(`fix-(\d+)`), false},       // fix-123
	{regexp.MustCompile(`feat-(\d+)`), false},      // feat-123
	{regexp.MustCompile(`bug-(\d+)`), false},       // bug-123
}

func (g *GitService) DetectIssueFromBranch() (string, error) {
	cmd := exec.Command("git", "branch", "--show-current")
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("failed to get current branch: %v", err)
	}

	branchName := strings.TrimSpace(string(output))

	for _, pattern := range issueBranchPatterns {
		if matches := pattern.re.FindStringSubmatch(branchName); len(matches) > 1 {
			result := matches[1]
			// Convert to uppercase for issue identifiers like GEN-123
			if pattern.upper {
				result = strings.ToUpper(result)
			}
			return result, nil
		}
	}

	return "", nil
}

func (g *GitService) CommitChangesWithOptions(message string, quiet *bool, noVerify *bool) error {
	args := []string{"commit", "-m", strings.TrimSpace(message)}
	if *noVerify {
		args = append(args, "--no-verify")
	}

	cmd := exec.Command("git", args...)
	if !*quiet {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to commit changes. %v", err)
	}

	return nil
}

// DetectAndPrepareChanges handles staging, file detection, and preparation
func (g *GitService) DetectAndPrepareChanges(opts *CommitOptions) (*PreCommitData, error) {
	if *opts.StageAll {
		if err := g.StageAll(); err != nil {
			return nil, err
		}
	}

	filesChan := make(chan []string, 1)
	diffChan := make(chan string, 1)

	if err := spinner.New().
		Title("Detecting changes").
		Action(func() {
			var files []string
			var diff string
			var err error

			// If auto-select is enabled, get all changes (not just staged)
			if *opts.AutoSelect {
				// Get all changes in working directory once, with their status
				allChanges, fileStatus, statusErr := g.GetAllChangesWithStatus()
				if statusErr != nil {
					filesChan <- []string{}
					diffChan <- ""
					return
				}

				// Get full diff of all changes including untracked files
				diff, err = g.GetDiffWithUntracked(allChanges, fileStatus)
				if err != nil {
					filesChan <- []string{}
					diffChan <- ""
					return
				}

				files = allChanges
			} else {
				// For normal flow, get only staged changes
				files, diff, err = g.DetectDiffChanges()
				if err != nil {
					filesChan <- []string{}
					diffChan <- ""
					return
				}
			}

			filesChan <- files
			diffChan <- diff
		}).
		Run(); err != nil {
		return nil, err
	}

	files, diff := <-filesChan, <-diffChan

	if len(files) == 0 {
		if *opts.AutoSelect {
			return nil, fmt.Errorf(
				"no changes found in working directory",
			)
		} else {
			return nil, fmt.Errorf(
				"no staged changes found. stage your changes manually, or automatically stage all changes with the `--all` flag, or use the `--auto` flag to let AI select changes",
			)
		}
	}

	relatedFiles := g.getRelatedFiles(files)

	// Auto-detect issue number from branch name if not provided
	issue := *opts.Issue
	if issue == "" {
		detectedIssue, err := g.DetectIssueFromBranch()
		if err == nil && detectedIssue != "" {
			issue = detectedIssue
			if !*opts.Quiet {
				color.New(color.FgCyan).Printf("Auto-detected issue: %s\n", detectedIssue)
			}
		}
	}

	return &PreCommitData{
		Files:        files,
		Diff:         diff,
		RelatedFiles: relatedFiles,
		Issue:        issue,
	}, nil
}

const (
	// maxRelatedFilesPerDir caps the file names taken from one directory.
	maxRelatedFilesPerDir = 50
	// maxRelatedDirEntries skips very large directories, such as node_modules.
	maxRelatedDirEntries = 1000
)

// getRelatedFiles discovers related files in the same directories
func (g *GitService) getRelatedFiles(files []string) map[string]string {
	relatedFiles := make(map[string]string)
	visitedDirs := make(map[string]bool)

	for _, file := range files {
		dir := filepath.Dir(file)
		if visitedDirs[dir] {
			continue
		}
		visitedDirs[dir] = true

		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) > maxRelatedDirEntries {
			continue
		}

		ls := make([]string, 0, min(len(entries), maxRelatedFilesPerDir))
		for i, entry := range entries {
			if i == maxRelatedFilesPerDir {
				ls = append(ls, "...")
				break
			}
			ls = append(ls, entry.Name())
		}
		relatedFiles[dir] = strings.Join(ls, ", ")
	}

	return relatedFiles
}

// ResetStaged resets the staged area, unstaging all files
func (g *GitService) ResetStaged() error {
	cmd := exec.Command("git", "reset", "-q")
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to reset staged files: %v", err)
	}
	return nil
}

// StageFiles stages specific files for commit
func (g *GitService) StageFiles(files []string) error {
	if len(files) == 0 {
		return nil
	}

	args := append([]string{"add"}, files...)
	cmd := exec.Command("git", args...)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to stage files %v: %v", files, err)
	}
	return nil
}

// ConfirmAction performs the actual commit and optional push
func (g *GitService) ConfirmAction(message string, quiet *bool, push *bool, dryRun *bool, noVerify *bool) error {
	if *dryRun {
		if !*quiet {
			color.New(color.FgYellow).Println("🔍 DRY RUN - No changes will be made")
			color.New(color.FgCyan).Printf("Would commit with message: %s\n", message)
			if *push {
				color.New(color.FgCyan).Println("Would push changes to remote repository")
			}
		}
		return nil
	}

	if err := g.CommitChangesWithOptions(message, quiet, noVerify); err != nil {
		return err
	}

	if !*quiet {
		color.New(color.FgGreen).Println("✔ Successfully committed!")
	}

	if *push {
		if err := g.PushChanges(quiet); err != nil {
			return err
		}

		if !*quiet {
			color.New(color.FgGreen).Println("✔ Successfully pushed!")
		}
	}

	return nil
}

func (g *GitService) GetDiff() (*PreCommitData, error) {
	// Get all remotes
	remotesOutput, err := exec.Command("git", "remote").Output()
	if err != nil {
		return nil, fmt.Errorf("failed to get remotes: %v", err)
	}
	remotes := strings.Fields(string(remotesOutput))
	if len(remotes) == 0 {
		return nil, fmt.Errorf("no git remotes configured")
	}

	// Prefer 'origin' if it exists
	remoteName := remotes[0]
	for _, r := range remotes {
		if r == "origin" {
			remoteName = r
			break
		}
	}

	// Fetch the remote to ensure it's up-to-date
	if err := exec.Command("git", "fetch", remoteName).Run(); err != nil {
		return nil, fmt.Errorf("failed to fetch remote '%s': %v", remoteName, err)
	}

	// Get remote details to find the HEAD branch
	defaultBranchOutput, err := exec.Command(
		"git",
		"remote",
		"show",
		remoteName,
	).Output()
	if err != nil {
		return nil, fmt.Errorf("failed to get details for remote '%s': %v", remoteName, err)
	}

	// Extract the HEAD branch name (e.g., 'main' or 'master')
	headBranchMatch := regexp.MustCompile(`HEAD branch: (.*)`).
		FindStringSubmatch(string(defaultBranchOutput))
	if len(headBranchMatch) < 2 {
		return nil, fmt.Errorf("could not determine HEAD branch for remote '%s'", remoteName)
	}
	headBranchName := headBranchMatch[1]

	// Diff against the remote's HEAD branch
	diff, err := exec.Command(
		"git",
		"diff",
		fmt.Sprintf("%s/%s", remoteName, headBranchName),
	).Output()
	if err != nil {
		return nil, fmt.Errorf("failed to get diff against '%s/%s': %v", remoteName, headBranchName, err)
	}

	return &PreCommitData{
		Diff:         string(diff),
		Files:        []string{},
		RelatedFiles: map[string]string{},
		Issue:        "",
	}, nil
}

func (g *GitService) CreatePullRequest(
	message string,
	quiet *bool,
	dryRun *bool,
	draft *bool,
) error {
	title, body, _ := strings.Cut(message, "\n")

	if *dryRun {
		if !*quiet {
			color.New(color.FgYellow).Println("🔍 DRY RUN - No changes will be made")
			color.New(color.FgCyan).
				Printf("Would create a pull request with title: %s\n", title)
		}
		return nil
	}

	branchOutput, err := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return fmt.Errorf("failed to get current branch name: %v", err)
	}
	branchName := strings.TrimSpace(string(branchOutput))

	remotesOutput, err := exec.Command("git", "remote").Output()
	if err != nil {
		return fmt.Errorf("failed to get remotes: %v", err)
	}
	remotes := strings.Fields(string(remotesOutput))
	if len(remotes) == 0 {
		return fmt.Errorf("no git remotes configured")
	}
	remoteName := remotes[0]
	for _, r := range remotes {
		if r == "origin" {
			remoteName = r
			break
		}
	}

	pushCmd := exec.Command("git", "push", "-u", remoteName, branchName)
	if !*quiet {
		pushCmd.Stdout = os.Stdout
		pushCmd.Stderr = os.Stderr
	}
	if err := pushCmd.Run(); err != nil {
		return fmt.Errorf("failed to push branch '%s' to remote '%s': %v", branchName, remoteName, err)
	}

	args := []string{"pr", "create", "--title", title, "--body", body}
	if *draft {
		args = append(args, "--draft")
	}

	cmd := exec.Command("gh", args...)
	if !*quiet {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to create pull request: %v", err)
	}

	if !*quiet {
		color.New(color.FgGreen).Println("✔ Successfully created a pull request!")
	}

	return nil
}
