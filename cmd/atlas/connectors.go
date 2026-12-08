package main

// Connector kinds this build can pull (each package registers itself).
import (
	_ "github.com/forgen-team/atlas/internal/connector/bitbucket"
	_ "github.com/forgen-team/atlas/internal/connector/confluence"
	_ "github.com/forgen-team/atlas/internal/connector/github"
	_ "github.com/forgen-team/atlas/internal/connector/jira"
	_ "github.com/forgen-team/atlas/internal/connector/notion"
	_ "github.com/forgen-team/atlas/internal/connector/slack"
	_ "github.com/forgen-team/atlas/internal/connector/viaclaude"
)
