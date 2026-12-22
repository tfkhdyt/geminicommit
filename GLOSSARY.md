# geminicommit

A CLI that writes git commit messages and pull request titles with an AI model.

## Language

**Auto flow**:
The commit flow in which the model selects the files and writes the commit message in one request.
_Avoid_: AI mode, auto mode

**Diff budget**:
The maximum amount of diff text that is sent to the model in one request.
_Avoid_: Diff limit, truncation cap

**Related files**:
The names of the files in the directories of the changed files, sent to the model as context.
_Avoid_: Neighboring files, sibling files
