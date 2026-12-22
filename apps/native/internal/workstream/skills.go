package workstream

import (
	_ "embed"
	"strings"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

// Droi's Workstream skills (ADR 0043): ways of working that are words, not
// code. The Runtime Overlay carries them to the Daemon, which offers them to
// every Session, so each says what a Session that leads no Workstream does
// with it. Their words are Droi's own.

//go:embed skills/autoresearch.md
var autoresearchSkill string

//go:embed skills/ledger.md
var ledgerSkill string

//go:embed skills/generative-ui.md
var generativeUISkill string

// SkillGenerativeUI is Droi's built-in skill for its native Markdown UI
// blocks. Unlike the Workstream skills it is offered to every Session.
const SkillGenerativeUI = "generative-ui"

// Skills are the Workstream skills (sessions.WorkstreamSkills) by name, each
// its SKILL.md. droid lists an overlay's skill ahead of its built-in ones,
// so a name here must be one no ordinary Session's built-in skill has.
func Skills() map[string]string {
	return map[string]string{
		sessions.SkillAutoresearch: autoresearchSkill,
		sessions.SkillLedger:       ledgerSkill,
	}
}

// BuiltinSkills are Droi's own skills that every Session gets, apart from the
// Workstream skills. The Runtime Overlay adds them before an app's or an
// extension's skills, so an extension cannot take their names.
func BuiltinSkills() map[string]string {
	return map[string]string{
		SkillGenerativeUI: generativeUISkill,
	}
}

// researchBrief is what the Research starter tells an Orchestrator before
// the user's first message. The Daemon keeps it for the model alone.
const researchBrief = `This Workstream was started with the Research starter: it is an autoresearch run. When the user's next message arrives, call the Skill tool with the skill "autoresearch" before you answer or call any other tool, and follow the skill as the orchestrator. That message is what the user wants made better. If the Skill tool does not offer autoresearch, tell the user that this computer's droid is too old for it and that updating droid brings it, and plan nothing in its place.`

// starterBrief is the brief of the starter a new Workstream names, "" for
// none; ok is false for a starter Droi does not have.
func starterBrief(starter string) (brief string, ok bool) {
	switch strings.TrimSpace(starter) {
	case "":
		return "", true
	case gateway.WorkstreamStarterResearch:
		return researchBrief, true
	}
	return "", false
}
