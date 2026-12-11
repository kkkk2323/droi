// Package readiness reads local Agent Readiness reports, scores them against
// the five-level readiness model, and caches reports captured from Sessions.
package readiness

import "github.com/kkkk2323/droi/apps/native/pkg/l10n"

// Category identifies one of the nine technical pillars of Agent Readiness.
type Category string

const (
	CategoryStyle         Category = "style"
	CategoryBuild         Category = "build"
	CategoryTesting       Category = "testing"
	CategoryDocs          Category = "docs"
	CategoryDevEnv        Category = "dev_env"
	CategoryDebugging     Category = "debugging"
	CategorySecurity      Category = "security"
	CategoryTaskDiscovery Category = "task_discovery"
	CategoryProduct       Category = "product"
	CategoryCustom        Category = "custom"
)

// Scope is whether a criterion is evaluated once for the repository or per
// application inside a monorepo.
type Scope string

const (
	ScopeRepository  Scope = "repository"
	ScopeApplication Scope = "application"
)

// Tier is a criterion's difficulty band shown on its card.
type Tier string

const (
	TierBasic        Tier = "basic"
	TierIntermediate Tier = "intermediate"
	TierAdvanced     Tier = "advanced"
)

// TierOf returns the difficulty band for a readiness level (1..5).
func TierOf(level int) Tier {
	switch {
	case level <= 2:
		return TierBasic
	case level == 3:
		return TierIntermediate
	default:
		return TierAdvanced
	}
}

// CategoryDef describes one technical pillar for display.
type CategoryDef struct {
	ID   Category
	Name string
}

// Categories are the nine built-in technical pillars in display order.
var Categories = []CategoryDef{
	{ID: CategoryStyle, Name: l10n.N("Style & Validation")},
	{ID: CategoryBuild, Name: l10n.N("Build System")},
	{ID: CategoryTesting, Name: l10n.N("Testing")},
	{ID: CategoryDocs, Name: l10n.N("Documentation")},
	{ID: CategoryDevEnv, Name: l10n.N("Development Environment")},
	{ID: CategoryDebugging, Name: l10n.N("Debugging & Observability")},
	{ID: CategorySecurity, Name: l10n.N("Security")},
	{ID: CategoryTaskDiscovery, Name: l10n.N("Task Discovery")},
	{ID: CategoryProduct, Name: l10n.N("Product & Experimentation")},
}

// LevelDef describes one of the five readiness levels.
type LevelDef struct {
	Level       int
	Name        string
	Description string
}

// Levels are the five Agent Readiness levels in order.
var Levels = []LevelDef{
	{Level: 1, Name: l10n.N("Functional"), Description: l10n.N("Code runs, but requires manual setup and lacks automated validation.")},
	{Level: 2, Name: l10n.N("Documented"), Description: l10n.N("Workflows are written down and some automation is in place.")},
	{Level: 3, Name: l10n.N("Standardized"), Description: l10n.N("Clear processes are defined, documented, and enforced through automation.")},
	{Level: 4, Name: l10n.N("Optimized"), Description: l10n.N("Fast feedback loops and data-driven improvement, measured continuously.")},
	{Level: 5, Name: l10n.N("Autonomous"), Description: l10n.N("Agents can operate independently, discover work, and maintain quality.")},
}

// LevelInfo returns the definition for level (clamped to 1..5).
func LevelInfo(level int) LevelDef {
	if level < 1 {
		level = 1
	}
	if level > len(Levels) {
		level = len(Levels)
	}
	return Levels[level-1]
}

// Criterion holds the static display metadata for one readiness criterion.
type Criterion struct {
	ID          string
	Name        string
	Description string
	Category    Category
	Level       int
	Scope       Scope
}

// Criteria are the 84 built-in criteria in display order.
var Criteria = []Criterion{
	{ID: "lint_config", Name: "Linter Configuration", Description: "Project has a linter configured to catch code quality issues", Category: CategoryStyle, Level: 1, Scope: ScopeApplication},
	{ID: "type_check", Name: "Type Checker", Description: "Project uses static type checking", Category: CategoryStyle, Level: 1, Scope: ScopeApplication},
	{ID: "formatter", Name: "Code Formatter", Description: "Project uses an automated code formatter", Category: CategoryStyle, Level: 1, Scope: ScopeApplication},
	{ID: "pre_commit_hooks", Name: "Pre-commit Hooks", Description: "Project uses pre-commit hooks to enforce quality checks", Category: CategoryStyle, Level: 2, Scope: ScopeApplication},
	{ID: "strict_typing", Name: "Strict Typing", Description: "TypeScript strict mode or mypy strict mode is enabled", Category: CategoryStyle, Level: 2, Scope: ScopeApplication},
	{ID: "naming_consistency", Name: "Naming Consistency", Description: "Consistent naming conventions enforced across the codebase", Category: CategoryStyle, Level: 3, Scope: ScopeApplication},
	{ID: "cyclomatic_complexity", Name: "Cyclomatic Complexity", Description: "Code maintains reasonable complexity thresholds", Category: CategoryStyle, Level: 5, Scope: ScopeApplication},
	{ID: "large_file_detection", Name: "Large File Detection", Description: "Tooling detects/prevents overly large files", Category: CategoryStyle, Level: 3, Scope: ScopeRepository},
	{ID: "dead_code_detection", Name: "Dead Code Detection", Description: "Dead code detection tooling configured", Category: CategoryStyle, Level: 3, Scope: ScopeApplication},
	{ID: "duplicate_code_detection", Name: "Duplicate Code Detection", Description: "Duplicate code (DRY) detection tooling configured", Category: CategoryStyle, Level: 3, Scope: ScopeApplication},
	{ID: "code_modularization", Name: "Code Modularization Enforcement", Description: "Tooling enforces code modularization and boundaries", Category: CategoryStyle, Level: 4, Scope: ScopeApplication},
	{ID: "tech_debt_tracking", Name: "Technical Debt Tracking", Description: "Tooling tracks technical debt markers", Category: CategoryStyle, Level: 3, Scope: ScopeRepository},
	{ID: "n_plus_one_detection", Name: "N+1 Query Detection", Description: "N+1 query detection tooling configured", Category: CategoryStyle, Level: 4, Scope: ScopeApplication},

	{ID: "build_cmd_doc", Name: "Build Command Documentation", Description: "Project documents how to build the code", Category: CategoryBuild, Level: 2, Scope: ScopeRepository},
	{ID: "deps_pinned", Name: "Dependencies Pinned", Description: "Project pins dependencies to specific versions", Category: CategoryBuild, Level: 2, Scope: ScopeRepository},
	{ID: "vcs_cli_tools", Name: "VCS CLI Tools", Description: "Version control CLI tools are installed and authenticated for automated checks", Category: CategoryBuild, Level: 2, Scope: ScopeRepository},
	{ID: "automated_pr_review", Name: "Automated PR Review Generation", Description: "System automatically generates code review comments on pull requests", Category: CategoryBuild, Level: 2, Scope: ScopeRepository},
	{ID: "agentic_development", Name: "Agentic Development", Description: "AI agents are integrated into the development workflow", Category: CategoryBuild, Level: 3, Scope: ScopeRepository},
	{ID: "fast_ci_feedback", Name: "Fast CI Feedback", Description: "CI pipeline provides feedback in under 10 minutes", Category: CategoryBuild, Level: 4, Scope: ScopeRepository},
	{ID: "build_performance_tracking", Name: "Build Performance Tracking", Description: "Build duration is measured and optimized", Category: CategoryBuild, Level: 4, Scope: ScopeRepository},
	{ID: "deployment_frequency", Name: "Deployment Frequency", Description: "System deploys multiple times per week with automation", Category: CategoryBuild, Level: 4, Scope: ScopeRepository},
	{ID: "single_command_setup", Name: "Single Command Setup", Description: "One command gets you from clone to running dev server", Category: CategoryBuild, Level: 3, Scope: ScopeRepository},
	{ID: "feature_flag_infrastructure", Name: "Feature Flag Infrastructure", Description: "Feature flag system configured for safe rollouts", Category: CategoryBuild, Level: 4, Scope: ScopeRepository},
	{ID: "release_notes_automation", Name: "Release Notes Automation", Description: "Automated release notes or changelog generation", Category: CategoryBuild, Level: 3, Scope: ScopeRepository},
	{ID: "progressive_rollout", Name: "Progressive Rollout", Description: "Canary or percentage-based deployments configured", Category: CategoryBuild, Level: 4, Scope: ScopeRepository},
	{ID: "rollback_automation", Name: "Rollback Automation", Description: "One-click or automated rollback capability", Category: CategoryBuild, Level: 4, Scope: ScopeRepository},
	{ID: "monorepo_tooling", Name: "Monorepo Tooling", Description: "Monorepo build tools properly configured", Category: CategoryBuild, Level: 2, Scope: ScopeRepository},
	{ID: "heavy_dependency_detection", Name: "Heavy Dependency Detection", Description: "Bundle size analysis and heavy dependency detection", Category: CategoryBuild, Level: 4, Scope: ScopeApplication},
	{ID: "unused_dependencies_detection", Name: "Unused Dependencies Detection", Description: "Tooling detects unused dependencies", Category: CategoryBuild, Level: 3, Scope: ScopeApplication},
	{ID: "version_drift_detection", Name: "Version Drift Detection", Description: "Tooling detects dependency version drift across packages", Category: CategoryBuild, Level: 3, Scope: ScopeRepository},
	{ID: "release_automation", Name: "Release Automation", Description: "Automated release/deployment pipelines configured", Category: CategoryBuild, Level: 3, Scope: ScopeRepository},
	{ID: "dead_feature_flag_detection", Name: "Dead Feature Flag Detection", Description: "Tooling detects stale/dead feature flags", Category: CategoryBuild, Level: 3, Scope: ScopeRepository},

	{ID: "unit_tests_exist", Name: "Unit Tests Exist", Description: "Project has unit tests", Category: CategoryTesting, Level: 1, Scope: ScopeApplication},
	{ID: "integration_tests_exist", Name: "Integration Tests Exist", Description: "Project has integration or end-to-end tests", Category: CategoryTesting, Level: 3, Scope: ScopeApplication},
	{ID: "unit_tests_runnable", Name: "Unit Tests Runnable", Description: "Unit tests can be run locally with a simple command", Category: CategoryTesting, Level: 2, Scope: ScopeApplication},
	{ID: "test_performance_tracking", Name: "Test Performance Tracking", Description: "Test suite duration is measured and monitored", Category: CategoryTesting, Level: 4, Scope: ScopeApplication},
	{ID: "flaky_test_detection", Name: "Flaky Test Detection", Description: "System identifies and tracks unstable tests", Category: CategoryTesting, Level: 4, Scope: ScopeApplication},
	{ID: "test_coverage_thresholds", Name: "Test Coverage Thresholds", Description: "Minimum coverage enforced in CI", Category: CategoryTesting, Level: 2, Scope: ScopeApplication},
	{ID: "test_naming_conventions", Name: "Test File Naming Conventions", Description: "Consistent test file naming enforcement", Category: CategoryTesting, Level: 3, Scope: ScopeApplication},
	{ID: "test_isolation", Name: "Test Isolation", Description: "Tests are configured for isolated/parallel execution", Category: CategoryTesting, Level: 4, Scope: ScopeApplication},
	{ID: "interactive_qa_exists", Name: "Interactive QA Exists", Description: "A documented, agent-followable path to interactively QA the application exists", Category: CategoryTesting, Level: 2, Scope: ScopeApplication},
	{ID: "interactive_qa_runnable", Name: "Interactive QA Runnable", Description: "An agent can actually bring the application up and interactively QA it end-to-end", Category: CategoryTesting, Level: 3, Scope: ScopeApplication},

	{ID: "agents_md", Name: "AGENTS.md File", Description: "Repository has an AGENTS.md file with instructions for autonomous agents", Category: CategoryDocs, Level: 2, Scope: ScopeRepository},
	{ID: "readme", Name: "README File", Description: "Repository has a README with basic information", Category: CategoryDocs, Level: 1, Scope: ScopeRepository},
	{ID: "automated_doc_generation", Name: "Automated Documentation Generation", Description: "System automatically generates or updates technical documentation", Category: CategoryDocs, Level: 2, Scope: ScopeRepository},
	{ID: "skills", Name: "Skills Configuration", Description: "Repository has skills defined following the Claude skills standard", Category: CategoryDocs, Level: 3, Scope: ScopeRepository},
	{ID: "documentation_freshness", Name: "Documentation Freshness", Description: "Documentation is kept up-to-date with code changes", Category: CategoryDocs, Level: 3, Scope: ScopeRepository},
	{ID: "api_schema_docs", Name: "API Schema Docs", Description: "OpenAPI or GraphQL schema for APIs", Category: CategoryDocs, Level: 3, Scope: ScopeApplication},
	{ID: "service_flow_documented", Name: "Service Architecture Documented", Description: "Architecture diagrams and service dependencies are documented", Category: CategoryDocs, Level: 3, Scope: ScopeRepository},
	{ID: "agents_md_validation", Name: "AGENTS.md Freshness Validation", Description: "Automation validates AGENTS.md stays consistent with code", Category: CategoryDocs, Level: 4, Scope: ScopeRepository},

	{ID: "devcontainer", Name: "Dev Container", Description: "Project has a development container configuration", Category: CategoryDevEnv, Level: 2, Scope: ScopeRepository},
	{ID: "env_template", Name: "Environment Template", Description: ".env.example or documented environment variables", Category: CategoryDevEnv, Level: 1, Scope: ScopeRepository},
	{ID: "local_services_setup", Name: "Local Services Setup", Description: "docker-compose or docs for local dependencies", Category: CategoryDevEnv, Level: 2, Scope: ScopeRepository},
	{ID: "database_schema", Name: "Database Schema", Description: "Schema definition files for databases", Category: CategoryDevEnv, Level: 2, Scope: ScopeApplication},
	{ID: "devcontainer_runnable", Name: "Devcontainer Runnable", Description: "Devcontainer builds and runs successfully", Category: CategoryDevEnv, Level: 3, Scope: ScopeRepository},

	{ID: "structured_logging", Name: "Structured Logging", Description: "Project uses structured logging for better observability", Category: CategoryDebugging, Level: 2, Scope: ScopeApplication},
	{ID: "distributed_tracing", Name: "Distributed Tracing", Description: "Application implements request tracing", Category: CategoryDebugging, Level: 3, Scope: ScopeApplication},
	{ID: "metrics_collection", Name: "Metrics Collection", Description: "Engineering telemetry for performance monitoring", Category: CategoryDebugging, Level: 3, Scope: ScopeApplication},
	{ID: "code_quality_metrics", Name: "Code Quality Metrics Dashboard", Description: "Coverage, complexity, and maintainability metrics are monitored", Category: CategoryDebugging, Level: 4, Scope: ScopeApplication},
	{ID: "error_tracking_contextualized", Name: "Error Tracking Contextualized", Description: "Sentry/Bugsnag with source maps and breadcrumbs", Category: CategoryDebugging, Level: 2, Scope: ScopeApplication},
	{ID: "alerting_configured", Name: "Alerting Configured", Description: "PagerDuty/OpsGenie or alert rules defined", Category: CategoryDebugging, Level: 3, Scope: ScopeApplication},
	{ID: "runbooks_documented", Name: "Runbooks Documented", Description: "Incident response playbooks exist", Category: CategoryDebugging, Level: 2, Scope: ScopeRepository},
	{ID: "deployment_observability", Name: "Deployment Observability", Description: "Can see deploy impact in real-time", Category: CategoryDebugging, Level: 4, Scope: ScopeApplication},
	{ID: "health_checks", Name: "Health Checks", Description: "Health check endpoints and liveness probes configured", Category: CategoryDebugging, Level: 3, Scope: ScopeApplication},
	{ID: "circuit_breakers", Name: "Circuit Breakers", Description: "Circuit breaker pattern implemented for resilience", Category: CategoryDebugging, Level: 4, Scope: ScopeApplication},
	{ID: "profiling_instrumentation", Name: "Profiling Instrumentation", Description: "Performance profiling infrastructure configured", Category: CategoryDebugging, Level: 4, Scope: ScopeApplication},

	{ID: "branch_protection", Name: "Branch Protection", Description: "Repository has branch protection rules", Category: CategorySecurity, Level: 2, Scope: ScopeRepository},
	{ID: "secret_scanning", Name: "Secret Scanning", Description: "Repository scans for accidentally committed secrets", Category: CategorySecurity, Level: 3, Scope: ScopeRepository},
	{ID: "codeowners", Name: "CODEOWNERS File", Description: "Repository has a CODEOWNERS file to assign ownership", Category: CategorySecurity, Level: 2, Scope: ScopeRepository},
	{ID: "automated_security_review", Name: "Automated Security Review Generation", Description: "System automatically generates security review reports or assessments", Category: CategorySecurity, Level: 2, Scope: ScopeRepository},
	{ID: "dependency_update_automation", Name: "Dependency Update Automation", Description: "Dependabot or Renovate configured", Category: CategorySecurity, Level: 2, Scope: ScopeRepository},
	{ID: "gitignore_comprehensive", Name: "Gitignore Comprehensive", Description: ".gitignore excludes secrets and build artifacts", Category: CategorySecurity, Level: 1, Scope: ScopeRepository},
	{ID: "dast_scanning", Name: "DAST Scanning", Description: "Dynamic Application Security Testing runs against the application", Category: CategorySecurity, Level: 4, Scope: ScopeApplication},
	{ID: "pii_handling", Name: "PII Handling", Description: "PII detection and handling tooling configured", Category: CategorySecurity, Level: 3, Scope: ScopeApplication},
	{ID: "privacy_compliance", Name: "Privacy Compliance", Description: "GDPR/CCPA compliance infrastructure configured", Category: CategorySecurity, Level: 4, Scope: ScopeRepository},
	{ID: "secrets_management", Name: "Secrets Management", Description: "Secure secrets management infrastructure configured", Category: CategorySecurity, Level: 2, Scope: ScopeRepository},
	{ID: "log_scrubbing", Name: "Sensitive Data Log Scrubbing", Description: "Log sanitization/scrubbing mechanisms configured", Category: CategorySecurity, Level: 3, Scope: ScopeApplication},
	{ID: "min_release_age", Name: "Minimum Dependency Release Age", Description: "Dependencies are not adopted immediately after release, mitigating supply chain attacks", Category: CategorySecurity, Level: 3, Scope: ScopeRepository},

	{ID: "issue_templates", Name: "Issue Templates", Description: "Structured issue templates exist", Category: CategoryTaskDiscovery, Level: 2, Scope: ScopeRepository},
	{ID: "issue_labeling_system", Name: "Issue Labeling System", Description: "Consistent priority/type/area labels", Category: CategoryTaskDiscovery, Level: 2, Scope: ScopeRepository},
	{ID: "backlog_health", Name: "Backlog Health", Description: "Issues have clear titles and recent activity", Category: CategoryTaskDiscovery, Level: 4, Scope: ScopeRepository},
	{ID: "pr_templates", Name: "PR Templates", Description: "Pull request templates exist", Category: CategoryTaskDiscovery, Level: 2, Scope: ScopeRepository},

	{ID: "product_analytics_instrumentation", Name: "Product Analytics Instrumentation", Description: "Mixpanel/Amplitude/PostHog instrumented", Category: CategoryProduct, Level: 3, Scope: ScopeApplication},
	{ID: "error_to_insight_pipeline", Name: "Error to Insight Pipeline", Description: "Errors flow from tracking to actionable issues", Category: CategoryProduct, Level: 5, Scope: ScopeApplication},
}

var criteriaByID = func() map[string]Criterion {
	m := make(map[string]Criterion, len(Criteria))
	for _, c := range Criteria {
		m[c.ID] = c
	}
	return m
}()

// LookupCriterion returns the built-in criterion metadata by ID.
func LookupCriterion(id string) (Criterion, bool) {
	c, ok := criteriaByID[id]
	return c, ok
}
