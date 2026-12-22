package service

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/charmbracelet/huh/spinner"
	"github.com/fatih/color"
	"google.golang.org/genai"
)

const (
	Gemini3ProPreview   = "gemini-3-pro-preview"
	Gemini3FlashPreview = "gemini-3-flash-preview"
)

//go:embed system_prompt.md
var systemPrompt string

//go:embed file_selection_prompt.md
var fileSelectionPrompt string

//go:embed combined_prompt.md
var combinedPrompt string

type GeminiService struct {
	systemPrompt string
}

// CommitOptions contains options for commit generation
type CommitOptions struct {
	StageAll        *bool
	AutoSelect      *bool
	UserContext     *string
	Model           *string
	ReasoningEffort *string
	NoConfirm       *bool
	Quiet           *bool
	Push            *bool
	DryRun          *bool
	ShowDiff        *bool
	MaxLength       *int
	Language        *string
	Issue           *string
	NoVerify        *bool
}

// PreCommitData contains data about the changes to be committed
type PreCommitData struct {
	Files        []string
	Diff         string
	RelatedFiles map[string]string
	Issue        string
}

// SelectFilesAndGenerateCommitOptions contains optional parameters for SelectFilesAndGenerateCommit
type SelectFilesAndGenerateCommitOptions struct {
	UserContext     *string
	RelatedFiles    *map[string]string
	ModelName       *string
	ReasoningEffort *string
	MaxLength       *int
	Language        *string
	Issue           *string
}

var defaultSafetySettings = []*genai.SafetySetting{
	{Category: genai.HarmCategoryHarassment, Threshold: genai.HarmBlockThresholdBlockNone},
	{Category: genai.HarmCategoryHateSpeech, Threshold: genai.HarmBlockThresholdBlockNone},
	{Category: genai.HarmCategoryDangerousContent, Threshold: genai.HarmBlockThresholdBlockNone},
	{Category: genai.HarmCategorySexuallyExplicit, Threshold: genai.HarmBlockThresholdBlockNone},
}

func NewGeminiClient(ctx context.Context, apiKey string, customBaseUrl *string) (*genai.Client, error) {
	baseUrl := ""
	if customBaseUrl != nil {
		baseUrl = *customBaseUrl
	}
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
		HTTPOptions: genai.HTTPOptions{
			BaseURL: baseUrl,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("error getting gemini client: %v", err)
	}
	return client, nil
}

func NewGeminiService() *GeminiService {
	return &GeminiService{systemPrompt: systemPrompt}
}

func (g *GeminiService) getModelTemperature(modelName string) float32 {
	if modelName == Gemini3ProPreview || modelName == Gemini3FlashPreview {
		return 1.0
	}
	return 0.2
}

// ReasoningEffortLevels lists the accepted values for the reasoning effort
// setting.
var ReasoningEffortLevels = []string{"minimal", "low", "medium", "high"}

// reasoningEffortToThinkingConfig maps a reasoning effort name to a thinking
// config. An empty effort returns nil, which keeps the model default.
func reasoningEffortToThinkingConfig(effort *string) (*genai.ThinkingConfig, error) {
	if effort == nil || strings.TrimSpace(*effort) == "" {
		return nil, nil
	}

	switch strings.ToLower(strings.TrimSpace(*effort)) {
	case "minimal":
		return &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelMinimal}, nil
	case "low":
		return &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelLow}, nil
	case "medium":
		return &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelMedium}, nil
	case "high":
		return &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelHigh}, nil
	default:
		return nil, fmt.Errorf(
			"invalid reasoning effort %q: use one of %s",
			*effort,
			strings.Join(ReasoningEffortLevels, ", "),
		)
	}
}

// GenerateCommitMessage creates a commit message using AI analysis with UI feedback
func (g *GeminiService) GenerateCommitMessage(
	client *genai.Client,
	ctx context.Context,
	data *PreCommitData,
	opts *CommitOptions,
) (string, error) {
	messageChan := make(chan string, 1)

	if !*opts.Quiet {
		if err := spinner.New().
			Title(fmt.Sprintf("AI is analyzing your changes. (Model: %s)", *opts.Model)).
			Action(func() {
				g.analyzeToChannel(client, ctx, data, opts, messageChan)
			}).
			Run(); err != nil {
			return "", err
		}
	} else {
		g.analyzeToChannel(client, ctx, data, opts, messageChan)
	}

	message := <-messageChan
	if !*opts.Quiet {
		underline := color.New(color.Underline)
		underline.Println("\nChanges analyzed!")
	}

	message = strings.TrimSpace(message)
	if message == "" {
		return "", fmt.Errorf("no commit messages were generated. try again")
	}

	return message, nil
}

// analyzeToChannel performs the actual AI analysis and sends result to channel
func (g *GeminiService) analyzeToChannel(
	client *genai.Client,
	ctx context.Context,
	data *PreCommitData,
	opts *CommitOptions,
	messageChan chan string,
) {
	message, err := g.AnalyzeChanges(
		client,
		ctx,
		data.Diff,
		opts.UserContext,
		&data.RelatedFiles,
		opts.Model,
		opts.ReasoningEffort,
		opts.MaxLength,
		opts.Language,
		&data.Issue,
	)
	if err != nil {
		messageChan <- ""
	} else {
		messageChan <- message
	}
}

func (g *GeminiService) GetUserPrompt(
	context *string,
	diff string,
	files []string,
	maxLength *int,
	language *string,
	issue *string,
	// lastCommits []string,
) (string, error) {
	if *context != "" {
		temp := fmt.Sprintf("Use the following context to understand intent: %s", *context)
		context = &temp
	} else {
		*context = ""
	}

	prompt := fmt.Sprintf(
		`%s

Code diff:
%s

Neighboring files:
%s

Requirements:
- Maximum commit message length: %d characters
- Language: %s`,
		*context,
		diff,
		strings.Join(files, ", "),
		*maxLength,
		*language,
	)

	return prompt, nil
}

// maxDiffChars is the maximum amount of diff text sent to the model.
const maxDiffChars = 100_000

// diffTruncationMarker shows the model that part of the diff was removed.
const diffTruncationMarker = "\n[... diff truncated ...]\n"

// limitDiff caps the diff text sent to the model. The budget is shared between
// the files in the diff, so one large file does not hide the rest.
func limitDiff(diff string, budget int) string {
	if len(diff) <= budget {
		return diff
	}
	if budget <= len(diffTruncationMarker) {
		return diff[:budget]
	}

	sections := splitDiffSections(diff)
	if len(sections) == 0 {
		return diff[:budget-len(diffTruncationMarker)] + diffTruncationMarker
	}

	// Reserve room for the marker of each section, so the total stays in budget.
	share := budget/len(sections) - len(diffTruncationMarker)
	if share < 1 {
		share = 1
	}

	var b strings.Builder
	for _, section := range sections {
		if len(section) <= share {
			b.WriteString(section)
			continue
		}
		b.WriteString(section[:share])
		b.WriteString(diffTruncationMarker)
	}

	result := b.String()
	if len(result) > budget {
		result = result[:budget-len(diffTruncationMarker)] + diffTruncationMarker
	}
	return result
}

// splitDiffSections splits a diff on file boundaries. Each section keeps its
// `diff --git` header.
func splitDiffSections(diff string) []string {
	if diff == "" {
		return nil
	}

	var sections []string
	var current strings.Builder
	for _, line := range strings.SplitAfter(diff, "\n") {
		if strings.HasPrefix(line, "diff --git ") && current.Len() > 0 {
			sections = append(sections, current.String())
			current.Reset()
		}
		current.WriteString(line)
	}
	if current.Len() > 0 {
		sections = append(sections, current.String())
	}
	return sections
}

// formatRelatedFiles formats a map of directory to files into a slice of strings
// in the format "dir/file"
func formatRelatedFiles(dirToFiles map[string]string) []string {
	relatedFilesArray := make([]string, 0, len(dirToFiles))
	for dir, ls := range dirToFiles {
		relatedFilesArray = append(relatedFilesArray, fmt.Sprintf("%s/%s", dir, ls))
	}
	return relatedFilesArray
}

func (g *GeminiService) AnalyzeChanges(
	geminiClient *genai.Client,
	ctx context.Context,
	diff string,
	userContext *string,
	relatedFiles *map[string]string,
	modelName *string,
	reasoningEffort *string,
	maxLength *int,
	language *string,
	issue *string,
	// lastCommits []string,
) (string, error) {
	// format relatedFiles to be dir : files
	relatedFilesArray := formatRelatedFiles(*relatedFiles)

	diff = limitDiff(diff, maxDiffChars)

	userPrompt, err := g.GetUserPrompt(userContext, diff, relatedFilesArray, maxLength, language, issue)
	if err != nil {
		return "", err
	}

	// Update system prompt to include language and length requirements
	enhancedSystemPrompt := g.systemPrompt
	if *language != "english" {
		enhancedSystemPrompt += fmt.Sprintf("\n\nIMPORTANT: Generate the commit message in %s language.", *language)
	}
	enhancedSystemPrompt += fmt.Sprintf("\n\nIMPORTANT: Keep the commit message under %d characters.", *maxLength)

	thinkingConfig, err := reasoningEffortToThinkingConfig(reasoningEffort)
	if err != nil {
		return "", err
	}

	temp := g.getModelTemperature(*modelName)
	var result string
	for attempt := range 2 {
		resp, err := geminiClient.Models.GenerateContent(ctx, *modelName, genai.Text(userPrompt), &genai.GenerateContentConfig{
			Temperature:    &temp,
			ThinkingConfig: thinkingConfig,
			SafetySettings: defaultSafetySettings,
			SystemInstruction: &genai.Content{
				Role:  genai.RoleUser,
				Parts: []*genai.Part{{Text: enhancedSystemPrompt}},
			},
		})
		if err != nil {
			if attempt == 1 {
				return "", err
			}
			continue
		}
		if resp == nil {
			if attempt == 1 {
				return "", fmt.Errorf("empty response from model")
			}
			continue
		}
		if len(resp.Candidates) == 0 {
			if attempt == 1 {
				return "", fmt.Errorf("empty response candidates from model")
			}
			continue
		}
		if resp.Candidates[0].Content == nil {
			if attempt == 1 {
				return "", fmt.Errorf("empty response content from model")
			}
			continue
		}
		if len(resp.Candidates[0].Content.Parts) == 0 {
			if attempt == 1 {
				return "", fmt.Errorf("empty response parts from model")
			}
			continue
		}
		if resp.Candidates[0].Content.Parts[0] == nil {
			if attempt == 1 {
				return "", fmt.Errorf("empty response part from model")
			}
			continue
		}
		result = resp.Candidates[0].Content.Parts[0].Text
		if strings.TrimSpace(result) == "" {
			if attempt == 1 {
				return "", fmt.Errorf("empty response text from model")
			}
			continue
		}
		break
	}

	result = strings.ReplaceAll(result, "```", "")
	result = strings.TrimSpace(result)

	return result, nil
}

// SelectFilesUsingAI lets the AI determine which files to stage based on the diff and context
func (g *GeminiService) SelectFilesUsingAI(
	geminiClient *genai.Client,
	ctx context.Context,
	diff string,
	userContext *string,
	modelName *string,
	reasoningEffort *string,
) ([]string, error) {
	prompt := fmt.Sprintf(
		`%s
Here's the code diff:
%s`,
		*userContext,
		diff,
	)

	enhancedSystemPrompt := fileSelectionPrompt

	thinkingConfig, err := reasoningEffortToThinkingConfig(reasoningEffort)
	if err != nil {
		return nil, err
	}

	temp := g.getModelTemperature(*modelName)
	resp, err := geminiClient.Models.GenerateContent(ctx, *modelName, genai.Text(prompt), &genai.GenerateContentConfig{
		Temperature:    &temp,
		ThinkingConfig: thinkingConfig,
		SafetySettings: defaultSafetySettings,
		SystemInstruction: &genai.Content{
			Role:  genai.RoleModel,
			Parts: []*genai.Part{{Text: enhancedSystemPrompt}},
		},
	})
	if err != nil {
		return nil, err
	}

	result := strings.TrimSpace(resp.Candidates[0].Content.Parts[0].Text)

	// Look for the file list in the response with more flexible matching
	var filesStr string
	if after, ok := strings.CutPrefix(result, "FILES:"); ok {
		// Direct match
		filesStr = after
	} else {
		// Try to find "FILES: ..." anywhere in the response
		lines := strings.Split(result, "\n")
		for _, line := range lines {
			trimmedLine := strings.TrimSpace(line)
			if after, ok := strings.CutPrefix(trimmedLine, "FILES:"); ok {
				filesStr = after
				break
			}
		}

		// If still not found, try to find any line that starts with a file path pattern
		if filesStr == "" {
			// Try to find pattern like: file1, file2, file3 or list of individual files
			// Look for common patterns in the response
			if idx := strings.Index(result, ":"); idx != -1 {
				potential := result[idx+1:]
				// Check if this contains common file extensions or paths
				if strings.Contains(potential, ".") || strings.Contains(potential, "/") || strings.Contains(potential, ",") {
					filesStr = potential
				}
			}
		}
	}

	if filesStr == "" {
		return nil, fmt.Errorf("AI response did not include file list in expected format. Response was: %s", result)
	}

	// Parse the file list
	files := strings.Split(filesStr, ",")
	for i, f := range files {
		// Remove any markdown formatting like backticks
		f = strings.Trim(f, "` \t\n\r")
		files[i] = strings.TrimSpace(f)
	}

	// Filter out empty strings
	var validFiles []string
	for _, f := range files {
		if f != "" {
			validFiles = append(validFiles, f)
		}
	}

	return validFiles, nil
}

// SelectFilesAndGenerateCommit combines file selection and commit message generation in a single AI request
func (g *GeminiService) SelectFilesAndGenerateCommit(
	geminiClient *genai.Client,
	ctx context.Context,
	diff string,
	opts *SelectFilesAndGenerateCommitOptions,
) ([]string, string, error) {
	// Validate required parameters
	if opts == nil {
		return nil, "", fmt.Errorf("options cannot be nil")
	}
	if opts.ModelName == nil {
		return nil, "", fmt.Errorf("ModelName cannot be nil")
	}
	if opts.MaxLength == nil {
		return nil, "", fmt.Errorf("MaxLength cannot be nil")
	}
	if opts.Language == nil {
		return nil, "", fmt.Errorf("Language cannot be nil")
	}
	if opts.RelatedFiles == nil {
		return nil, "", fmt.Errorf("RelatedFiles cannot be nil")
	}

	// Format relatedFiles to be dir : files
	relatedFilesArray := formatRelatedFiles(*opts.RelatedFiles)

	diff = limitDiff(diff, maxDiffChars)

	// Build user prompt with context, diff, and requirements
	contextStr := ""
	if opts.UserContext != nil && *opts.UserContext != "" {
		contextStr = fmt.Sprintf("Use the following context to understand intent: %s\n\n", *opts.UserContext)
	}

	prompt := fmt.Sprintf(
		`%sHere's the code diff:
%s

Neighboring files:
%s

Requirements:
- Maximum commit message length: %d characters
- Language: %s`,
		contextStr,
		diff,
		strings.Join(relatedFilesArray, ", "),
		*opts.MaxLength,
		*opts.Language,
	)

	// Build enhanced system prompt
	enhancedSystemPrompt := combinedPrompt
	if *opts.Language != "english" {
		enhancedSystemPrompt += fmt.Sprintf("\n\nIMPORTANT: Generate the commit message in %s language.", *opts.Language)
	}
	enhancedSystemPrompt += fmt.Sprintf("\n\nIMPORTANT: Keep the commit message under %d characters.", *opts.MaxLength)

	thinkingConfig, err := reasoningEffortToThinkingConfig(opts.ReasoningEffort)
	if err != nil {
		return nil, "", err
	}

	temp := g.getModelTemperature(*opts.ModelName)
	resp, err := geminiClient.Models.GenerateContent(ctx, *opts.ModelName, genai.Text(prompt), &genai.GenerateContentConfig{
		Temperature:    &temp,
		ThinkingConfig: thinkingConfig,
		SafetySettings: defaultSafetySettings,
		SystemInstruction: &genai.Content{
			Role:  genai.RoleModel,
			Parts: []*genai.Part{{Text: enhancedSystemPrompt}},
		},
	})
	if err != nil {
		return nil, "", err
	}

	// Defensive checks to prevent panics
	if resp == nil {
		return nil, "", fmt.Errorf("API response is nil")
	}
	if len(resp.Candidates) == 0 {
		return nil, "", fmt.Errorf("API response contains no candidates")
	}
	if resp.Candidates[0].Content == nil {
		return nil, "", fmt.Errorf("API response candidate content is nil")
	}
	if len(resp.Candidates[0].Content.Parts) == 0 {
		return nil, "", fmt.Errorf("API response candidate content contains no parts")
	}
	if resp.Candidates[0].Content.Parts[0] == nil {
		return nil, "", fmt.Errorf("API response candidate part is nil")
	}
	if resp.Candidates[0].Content.Parts[0].Text == "" {
		return nil, "", fmt.Errorf("API response candidate part text is empty")
	}

	result := strings.TrimSpace(resp.Candidates[0].Content.Parts[0].Text)

	// Parse files from response
	var filesStr string
	lines := strings.Split(result, "\n")
	foundFilesSection := false
	var filesLines []string

	for _, line := range lines {
		trimmedLine := strings.TrimSpace(line)

		// Check if this line starts the FILES section
		if strings.HasPrefix(trimmedLine, "FILES:") {
			foundFilesSection = true
			// Extract the part after "FILES:"
			afterPrefix := strings.TrimSpace(strings.TrimPrefix(trimmedLine, "FILES:"))
			if afterPrefix != "" {
				filesLines = append(filesLines, afterPrefix)
			}
			continue
		}

		// If we're in the files section, collect lines until we hit COMMIT_MESSAGE
		if foundFilesSection {
			// Stop if we hit COMMIT_MESSAGE section
			if strings.HasPrefix(trimmedLine, "COMMIT_MESSAGE:") {
				break
			}
			filesLines = append(filesLines, line)
		}
	}

	if len(filesLines) > 0 {
		filesStr = strings.TrimSpace(strings.Join(filesLines, " "))
	} else {
		// Fallback: try to find files using the old method
		if after, ok := strings.CutPrefix(result, "FILES:"); ok {
			// Stop at COMMIT_MESSAGE if present
			if idx := strings.Index(after, "COMMIT_MESSAGE:"); idx != -1 {
				filesStr = strings.TrimSpace(after[:idx])
			} else {
				filesStr = strings.TrimSpace(after)
			}
		}
	}

	if filesStr == "" {
		return nil, "", fmt.Errorf("AI response did not include file list in expected format. Response was: %s", result)
	}

	// Parse the file list
	files := strings.Split(filesStr, ",")
	for i, f := range files {
		f = strings.Trim(f, "` \t\n\r")
		files[i] = strings.TrimSpace(f)
	}

	// Filter out empty strings
	var validFiles []string
	for _, f := range files {
		if f != "" {
			validFiles = append(validFiles, f)
		}
	}

	// Parse commit message from response
	var commitMessage string
	foundCommitSection := false
	var commitLines []string

	for _, line := range lines {
		trimmedLine := strings.TrimSpace(line)

		// Check if this line starts the COMMIT_MESSAGE section
		if strings.HasPrefix(trimmedLine, "COMMIT_MESSAGE:") {
			foundCommitSection = true
			// Extract the part after "COMMIT_MESSAGE:"
			afterPrefix := strings.TrimSpace(strings.TrimPrefix(trimmedLine, "COMMIT_MESSAGE:"))
			if afterPrefix != "" {
				commitLines = append(commitLines, afterPrefix)
			}
			continue
		}

		// If we're in the commit message section, collect lines
		if foundCommitSection {
			// Stop if we hit another section marker (like FILES:)
			if strings.HasPrefix(trimmedLine, "FILES:") {
				break
			}
			// Collect the line (preserve empty lines for commit message formatting)
			commitLines = append(commitLines, line)
		}
	}

	if len(commitLines) > 0 {
		commitMessage = strings.Join(commitLines, "\n")
		// Remove any markdown code blocks
		commitMessage = strings.ReplaceAll(commitMessage, "```", "")
		commitMessage = strings.TrimSpace(commitMessage)
	}

	if commitMessage == "" {
		return nil, "", fmt.Errorf("AI response did not include commit message in expected format. Response was: %s", result)
	}

	return validFiles, commitMessage, nil
}
