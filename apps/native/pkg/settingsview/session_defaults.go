package settingsview

import (
	"maps"
	"slices"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

func constStr(v string) func() string { return func() string { return v } }

func modelLabel(list []models.Choice, id string) string {
	if i := slices.IndexFunc(list, func(m models.Choice) bool { return m.ID == id }); i >= 0 {
		return list[i].Label
	}
	return id
}

// settingRowDesc is kit.SettingRow whose description updates reactively.
func settingRowDesc(k *kit.Kit, title string, desc func() string, control, below func()) ui.Element {
	t := k.T
	return k.SettingRowWith(func() {
		k.Text(title, k.Dense(13, 14), k.Dense(18, 20)).Role(ui.RoleHeading).Style(style.FontWeight(style.Medium))
		ui.Show(func() bool { return desc() != "" }, func() {
			kit.TextOf(k, desc, k.Dense(12, 13), k.Dense(18, 20)).Style(style.TextColor(t.MutedForeground), style.MarginTop(k.Px(3)))
		})
	}, "", control, below)
}

// SessionDefaults is Settings' Session defaults section: what a new
// Session starts with, read from and saved to the Daemon. note is the line
// under the section's heading, "" to say the defaults are shared with the
// droid CLI and the Factory App on this computer; banner, when set, draws
// what the app has to say above the settings.
func (s *Settings) SessionDefaults(note string, banner func()) {
	k := s.env.Kit()
	t := k.T
	if note == "" {
		note = l10n.L("Shared with the droid CLI and the Factory App on this computer. Existing Sessions keep their settings.")
	}
	k.Text(note, 13, 19.5).Style(style.TextColor(t.MutedForeground), style.MarginTop(-k.Px(16)))
	if banner != nil {
		banner()
	}

	dvSig := s.env.Defaults.Subscribe()
	ui.Show(func() bool { return dvSig.Get() != nil }, func() {
		s.sessionDefaultsBody(k, dvSig)
	}, func() {
		k.Text(l10n.L("Loading session defaults…"), 14, 20).Style(style.TextColor(t.MutedForeground))
	})
}

func (s *Settings) sessionDefaultsBody(k *kit.Kit, dvSig *ui.Signal[*defaults.View]) {
	t := k.T
	cur := func() defaults.View {
		if dv := dvSig.Get(); dv != nil {
			return *dv
		}
		return defaults.View{}
	}
	peek := func() defaults.View {
		if dv := dvSig.Peek(); dv != nil {
			return *dv
		}
		return defaults.View{}
	}
	save := func(p defaults.Patch) {
		if dv := dvSig.Peek(); dv != nil {
			s.SaveDefaults(*dv, p)
		}
	}
	str := func(v string) *string { return &v }
	locked := func(key string) func() bool {
		return func() bool { return cur().Locked[key] }
	}
	orgManaged := l10n.L("Managed by your organization.")
	descIf := func(key, otherwise string) func() string {
		return func() string {
			if cur().Locked[key] {
				return orgManaged
			}
			return otherwise
		}
	}
	efforts := func(model, current string) []kit.Option {
		var out []kit.Option
		for _, e := range defaults.ReasoningChoices(cur().Models, model, current) {
			out = append(out, kit.Option{Value: e, Label: EffortLabel(e)})
		}
		return out
	}
	autonomyOpts := func() []kit.Option {
		avail := cur().AvailableAutonomyLevels
		out := make([]kit.Option, 0, len(avail))
		for _, l := range avail {
			out = append(out, kit.Option{Value: l, Label: models.AutonomyLabels[l]})
		}
		return out
	}
	pickableWithAuto := func() []models.Choice { return defaults.PickableModels(cur().Models, true) }
	pickableNoAuto := func() []models.Choice { return defaults.PickableModels(cur().Models, false) }

	modes := make([]kit.Option, len(defaults.InteractionModes))
	for i, m := range defaults.InteractionModes {
		modes[i] = kit.Option{Value: m.Value, Label: m.Label}
	}

	k.SettingGroup(l10n.L("Model and autonomy"), "",
		func() {
			settingRowDesc(k, l10n.L("Model"), descIf("modelId", ""), func() {
				ModelField(k, s.env.Prefs, l10n.L("Default model"), locked("modelId"), s.Flag("model:default"), &s.picker,
					pickableWithAuto, func() string { return cur().ModelID }, func(next string) {
						dv := peek()
						p := defaults.Patch{ModelID: str(next)}
						// A level the new model lacks would be refused; start from its first.
						if sup := defaults.ReasoningChoices(dv.Models, next, ""); len(sup) > 0 && !slices.Contains(sup, dv.ReasoningEffort) {
							p.ReasoningEffort = str(sup[0])
						}
						save(p)
					})
			}, nil)
		},
		func() {
			settingRowDesc(k, l10n.L("Reasoning level"), descIf("reasoningEffort", ""), func() {
				s.Select(l10n.N("Default reasoning level"),
					func() string { return cur().ReasoningEffort },
					func() []kit.Option { dv := cur(); return efforts(dv.ModelID, dv.ReasoningEffort) },
					locked("reasoningEffort"),
					func(next string) { save(defaults.Patch{ReasoningEffort: str(next)}) },
				)
			}, nil)
		},
		func() {
			k.SettingRow(l10n.L("Interaction mode"), l10n.L("Auto starts working right away; Spec plans with you before it changes anything."), func() {
				s.Select(l10n.N("Default interaction mode"),
					func() string { return cur().InteractionMode },
					func() []kit.Option { return modes },
					locked("interactionMode"),
					func(next string) { save(defaults.Patch{InteractionMode: str(next)}) },
				)
			}, nil)
		},
		func() {
			autonomyLevel := func() string {
				if level := cur().AutonomyLevel; level != "" {
					return level
				}
				return "off"
			}
			autonomyDesc := func() string {
				if desc := l10n.T(defaults.AutonomyDescriptions[autonomyLevel()]); desc != "" {
					return desc
				}
				return l10n.L("How much Droid may do without asking for approval.")
			}
			settingRowDesc(k, l10n.L("Autonomy level"), autonomyDesc, func() {
				s.Select(l10n.N("Default autonomy level"),
					autonomyLevel,
					autonomyOpts,
					locked("autonomyLevel"),
					func(next string) { save(defaults.Patch{AutonomyLevel: str(next)}) },
				)
			}, nil)
		},
	)

	const follow = "follow-droid"
	toolModeOpts := []kit.Option{{Value: follow, Label: l10n.L("Follow droid settings")}}
	for _, m := range defaults.ToolModes {
		toolModeOpts = append(toolModeOpts, kit.Option{Value: string(m), Label: defaults.ToolModeLabels[m]})
	}
	toolModeSig := kit.SubscribeComparable(func() string {
		if v := string(defaults.DefaultToolMode(s.env.Prefs)); v != "" {
			return v
		}
		return follow
	}, s.env.Prefs.OnChange)
	scriptModelsSig := kit.Subscribe(func() []string {
		return prefs.ScriptModels.Get(s.env.Prefs)
	}, s.env.Prefs.OnChange, slices.Equal)
	addableScript := ui.NewMemoFunc(func() []models.Choice {
		added := scriptModelsSig.Get()
		var out []models.Choice
		for _, m := range defaults.PickableModels(cur().Models, true) {
			if !slices.Contains(added, m.ID) {
				out = append(out, m)
			}
		}
		return out
	}, choicesEqual)

	k.SettingGroup(l10n.L("Tool calls"), "", func() {
		k.SettingRow(l10n.L("Mode"), l10n.L("Script lets the model call tools from a small program that can batch and filter them. Only the models Factory lists, and the ones added under Script models, can use it; any other model uses Direct. A Session keeps its mode until its model changes. Kept on this device."), func() {
			s.Select(l10n.N("Default tool calls"), toolModeSig.Get, func() []kit.Option { return toolModeOpts }, nil, func(next string) {
				toolModeSig.Set(next)
				if next == follow {
					next = ""
				}
				defaults.SetDefaultToolMode(s.env.Prefs, defaults.ToolMode(next))
			})
		}, nil)

		storeScriptModels := func(next []string) {
			prefs.ScriptModels.Set(s.env.Prefs, next)
			scriptModelsSig.Set(next)
		}
		k.SettingRow(l10n.L("Script models"), l10n.L("Factory lists the models that may use Script. A model added here may use it too, with the Key Pool on; droid picks the change up within a few minutes, with no restart. A Session keeps its mode until its model changes."), nil, func() {
			ui.Column().Role(ui.RoleList).Label(l10n.L("Script models")).Style(style.Gap(k.Px(8))).Children(func() {
				ui.For(scriptModelsSig, func(id string) string { return id }, func(id string) {
					modelID := id
					labelFn := func() string { return modelLabel(cur().Models, modelID) }
					ui.Row().Key(modelID).Role(ui.RoleListItem).Label(labelFn).Style(style.Gap(k.Px(8))).Children(func() {
						kit.TextOf(k, labelFn, 14, 20).Style(style.TextColor(t.Foreground), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
						k.IconButton("x", l10n.L("Remove the %s Script model", modelLabel(peek().Models, modelID)), 32).
							Label(func() string { return l10n.L("Remove the %s Script model", labelFn()) }).
							OnClick(func() {
								storeScriptModels(slices.DeleteFunc(slices.Clone(scriptModelsSig.Peek()), func(v string) bool { return v == modelID }))
							})
					})
				})
				ui.Show(func() bool { return len(addableScript.Get()) > 0 }, func() {
					ui.Row().Children(func() {
						ModelField(k, s.env.Prefs, l10n.L("Add a Script model"), nil, s.Flag("model:script-models"), &s.picker, addableScript.Get, constStr(""), func(id string) {
							storeScriptModels(append(slices.Clone(scriptModelsSig.Peek()), id))
						})
					})
				})
			})
		})
	})

	const sameAsMain = "same-as-main"
	k.SettingGroup(l10n.L("Spec mode"), "",
		func() {
			k.SettingRow(l10n.L("Model"), "", func() {
				ModelFieldOr(k, s.env.Prefs, l10n.L("Spec mode model"), constStr(l10n.L("Same as main")), locked("specModeModelId"), s.Flag("model:spec"), &s.picker,
					pickableWithAuto, func() string { return cur().SpecModeModelID }, func(next string) {
						save(defaults.Patch{SpecModeModelID: str(next), SpecModeReasoningEffort: str("")})
					})
			}, nil)
		},
		func() {
			k.SettingRow(l10n.L("Reasoning level"), "", func() {
				specEffortValue := func() string {
					if v := cur().SpecModeReasoningEffort; v != "" {
						return v
					}
					return sameAsMain
				}
				specEffortOpts := func() []kit.Option {
					dv := cur()
					model := dv.SpecModeModelID
					if model == "" {
						model = dv.ModelID
					}
					c := dv.SpecModeReasoningEffort
					if c == "" {
						c = dv.ReasoningEffort
					}
					return append([]kit.Option{{Value: sameAsMain, Label: l10n.L("Same as main")}}, efforts(model, c)...)
				}
				s.Select(l10n.N("Spec mode reasoning level"), specEffortValue, specEffortOpts, locked("specModeReasoningEffort"), func(next string) {
					if next == sameAsMain {
						next = ""
					}
					save(defaults.Patch{SpecModeReasoningEffort: str(next)})
				})
			}, nil)
		},
		func() {
			const custom = "custom…"
			specSaveValue := func() string {
				dv := cur()
				paths := defaults.SpecSavePaths(dv.UserFactoryDir)
				choice := defaults.SpecSaveChoiceOf(dv.SpecSaveDir, paths)
				if choice == defaults.SpecCustom {
					return dv.SpecSaveDir
				}
				return string(choice)
			}
			specSaveOpts := func() []kit.Option {
				dv := cur()
				paths := defaults.SpecSavePaths(dv.UserFactoryDir)
				choice := defaults.SpecSaveChoiceOf(dv.SpecSaveDir, paths)
				opts := []kit.Option{
					{Value: string(defaults.SpecUser), Label: l10n.L("User home")},
					{Value: string(defaults.SpecProject), Label: l10n.L("Project")},
				}
				if choice == defaults.SpecCustom {
					opts = append(opts, kit.Option{Value: dv.SpecSaveDir, Label: l10n.L("Custom: %s", dv.SpecSaveDir)})
				}
				if s.env.PickFolder != nil {
					opts = append(opts, kit.Option{Value: custom, Label: l10n.L("Custom…")})
				}
				return opts
			}
			specSaveDesc := func() string {
				dv := cur()
				if dv.Locked["specSaveDir"] {
					return orgManaged
				}
				paths := defaults.SpecSavePaths(dv.UserFactoryDir)
				switch defaults.SpecSaveChoiceOf(dv.SpecSaveDir, paths) {
				case defaults.SpecProject:
					return l10n.L("Specs go to the project's %s, or %s outside a project.", paths.Project, paths.User)
				case defaults.SpecCustom:
					return l10n.L("Specs from every Session go to this folder.")
				default:
					return l10n.L("Specs go to %s.", paths.User)
				}
			}
			settingRowDesc(k, l10n.L("Save folder"), specSaveDesc, func() {
				s.Select(l10n.N("Spec save folder"), specSaveValue, specSaveOpts, locked("specSaveDir"), func(next string) {
					dv := peek()
					paths := defaults.SpecSavePaths(dv.UserFactoryDir)
					switch next {
					case custom:
						go func() {
							if dir := s.env.PickFolder(l10n.L("Choose a spec folder")); dir != "" {
								s.env.Update(func() { save(defaults.Patch{SpecSaveDir: &dir}) })
							}
						}()
					case string(defaults.SpecUser):
						save(defaults.Patch{SpecSaveDir: str("")})
					case string(defaults.SpecProject):
						save(defaults.Patch{SpecSaveDir: str(paths.Project)})
					}
				})
			}, nil)
		},
	)

	compactionLimit := func() int {
		if limit := cur().CompactionTokenLimit; limit != 0 {
			return limit
		}
		return defaults.DefaultCompactionLimit
	}
	limitKeys := ui.NewMemoFunc(func() []string {
		return slices.Sorted(maps.Keys(cur().CompactionTokenLimitPerModel))
	}, slices.Equal)
	addableCompaction := ui.NewMemoFunc(func() []models.Choice {
		dv := cur()
		var out []models.Choice
		for _, m := range defaults.PickableModels(dv.Models, true) {
			if _, ok := dv.CompactionTokenLimitPerModel[m.ID]; !ok {
				out = append(out, m)
			}
		}
		return out
	}, choicesEqual)
	withCompactionLimit := func(id string, tokens int, keep bool) map[string]int {
		next := maps.Clone(peek().CompactionTokenLimitPerModel)
		if next == nil {
			next = map[string]int{}
		}
		if keep {
			next[id] = tokens
		} else {
			delete(next, id)
		}
		return next
	}

	k.SettingGroup(l10n.L("Compaction"), "",
		func() {
			k.SettingRow(l10n.L("Compact automatically"), l10n.L("New Sessions compact their history once it passes the token limit."), func() {
				k.ToggleWith(l10n.L("Compact automatically"),
					func() bool { return cur().CompactionThresholdCheckEnabled },
					locked("compactionThresholdCheckEnabled"),
					func() {
						next := !peek().CompactionThresholdCheckEnabled
						save(defaults.Patch{CompactionThresholdCheckEnabled: &next})
					},
				)
			}, nil)
		},
		func() {
			k.SettingRow(l10n.L("Token limit"), "", func() {
				s.Select(l10n.N("Compaction token limit"),
					func() string { return strconv.Itoa(compactionLimit()) },
					func() []kit.Option { return limitOptions(compactionLimit()) },
					locked("compactionTokenLimit"),
					func(next string) {
						n, _ := strconv.Atoi(next)
						save(defaults.Patch{CompactionTokenLimit: &n})
					},
				)
			}, nil)
		},
		func() {
			disabled := locked("compactionTokenLimitPerModel")
			settingRowDesc(k, l10n.L("Limits for specific models"), descIf("compactionTokenLimitPerModel", l10n.L("Override the token limit for a model.")), nil, func() {
				ui.Column().Role(ui.RoleList).Label(l10n.L("Model compaction limits")).Style(style.Gap(k.Px(8))).Children(func() {
					ui.For(limitKeys, func(id string) string { return id }, func(id string) {
						modelID := id
						nameFn := func() string { return modelLabel(cur().Models, modelID) }
						initialName := modelLabel(peek().Models, modelID)
						tokensFn := func() int { return cur().CompactionTokenLimitPerModel[modelID] }
						ui.Row().Key(modelID).Role(ui.RoleListItem).Label(nameFn).Style(style.Gap(k.Px(8))).Children(func() {
							kit.TextOf(k, nameFn, 14, 20).Style(style.TextColor(t.Foreground), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
							s.Select(l10n.L("%s compaction limit", initialName),
								func() string { return strconv.Itoa(tokensFn()) },
								func() []kit.Option { return limitOptions(tokensFn()) },
								disabled,
								func(next string) {
									n, _ := strconv.Atoi(next)
									save(defaults.Patch{CompactionTokenLimitPerModel: withCompactionLimit(modelID, n, true)})
								},
							)
							k.IconButton("x", l10n.L("Remove the %s limit", initialName), 32).
								Label(func() string { return l10n.L("Remove the %s limit", nameFn()) }).
								Disabled(disabled).
								OnClick(func() {
									save(defaults.Patch{CompactionTokenLimitPerModel: withCompactionLimit(modelID, 0, false)})
								})
						})
					})
					ui.Row().Children(func() {
						ModelField(k, s.env.Prefs, l10n.L("Add a model limit"),
							func() bool { return disabled() || len(addableCompaction.Get()) == 0 },
							s.Flag("model:compaction-limit"), &s.picker, addableCompaction.Get, constStr(""),
							func(id string) {
								limit := peek().CompactionTokenLimit
								if limit == 0 {
									limit = defaults.DefaultCompactionLimit
								}
								save(defaults.Patch{CompactionTokenLimitPerModel: withCompactionLimit(id, limit, true)})
							})
					})
				})
			})
		},
		func() {
			k.SettingRow(l10n.L("Summary model"), l10n.L("The model that writes the summary."), func() {
				summaryModel := func() string {
					if v := cur().CompactionModel; v != defaults.CurrentModel {
						return v
					}
					return ""
				}
				ModelFieldOr(k, s.env.Prefs, l10n.L("Compaction model"), constStr(l10n.L("Current model")), locked("compactionModel"), s.Flag("model:compaction"), &s.picker,
					pickableNoAuto, summaryModel, func(next string) {
						if next == "" {
							next = defaults.CurrentModel
						}
						save(defaults.Patch{CompactionModel: str(next)})
					})
			}, nil)
		},
	)

	const inherit = "inherit"
	k.SettingGroup(l10n.L("Subagents"), "",
		func() {
			subagentAutonomyValue := func() string {
				if v := cur().SubagentAutonomyLevel; v != "" {
					return v
				}
				return inherit
			}
			subagentAutonomyOpts := func() []kit.Option {
				return append([]kit.Option{{Value: inherit, Label: l10n.L("Inherit (calling session)")}}, autonomyOpts()...)
			}
			k.SettingRow(l10n.L("Autonomy level"), "", func() {
				s.Select(l10n.N("Subagent autonomy level"), subagentAutonomyValue, subagentAutonomyOpts, locked("subagentAutonomyLevel"), func(next string) {
					save(defaults.Patch{SubagentAutonomyLevel: str(next)})
				})
			}, nil)
		},
		func() {
			const modelDefault = "model-default"
			k.SettingRow(l10n.L("Task models"), l10n.L("The model and reasoning level for subagents started with light, medium or heavy complexity."), nil, func() {
				ui.Column().Style(style.Gap(k.Px(8))).Children(func() {
					for _, tier := range subagentTierLabels {
						tier := tier
						tierModel := func() string { return cur().SubagentModelSettings[tier.id+"Model"] }
						tierEffort := func() string { return cur().SubagentModelSettings[tier.id+"ReasoningEffort"] }
						ui.Row().Key(tier.id).Style(style.Gap(k.Px(8))).Children(func() {
							k.Text(l10n.T(tier.name), 14, 20).Style(style.SingleLine(true), style.Width(k.Px(112)), style.NoShrink(true))
							ModelFieldOr(k, s.env.Prefs, l10n.T(tier.model), constStr(l10n.L("Inherit (calling session)")),
								locked("subagent."+tier.id+"Model"), s.Flag("model:subagent-"+tier.id), &s.picker,
								pickableWithAuto, tierModel, func(next string) {
									p := defaults.Patch{SubagentModelSettings: defaults.WithSubagentTierModel(peek().SubagentModelSettings, tier.id, next)}
									if next == "" {
										p.SubagentInheritTiers = []string{tier.id}
									}
									save(p)
								})
							ui.Show(func() bool { return tierModel() != "" }, func() {
								tierEffortValue := func() string {
									if v := tierEffort(); v != "" {
										return v
									}
									return modelDefault
								}
								tierEffortOpts := func() []kit.Option {
									return append([]kit.Option{{Value: modelDefault, Label: l10n.L("Model default")}}, efforts(tierModel(), tierEffort())...)
								}
								s.Select(tier.reasoning, tierEffortValue, tierEffortOpts, locked("subagent."+tier.id+"ReasoningEffort"), func(next string) {
									if next == modelDefault {
										next = ""
									}
									save(defaults.Patch{SubagentModelSettings: defaults.WithSubagentTierReasoning(peek().SubagentModelSettings, tier.id, next)})
								})
							})
						})
					}
				})
			})
		},
	)
}

func choicesEqual(a, b []models.Choice) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !choiceEqual(&a[i], &b[i]) {
			return false
		}
	}
	return true
}

// subagentTierLabels name the Subagent complexity tiers, in
// defaults.SubagentTiers' order.
var subagentTierLabels = []struct{ id, name, model, reasoning string }{
	{"light", l10n.N("Light task"), l10n.N("Light task model"), l10n.N("Light task reasoning level")},
	{"medium", l10n.N("Medium task"), l10n.N("Medium task model"), l10n.N("Medium task reasoning level")},
	{"heavy", l10n.N("Heavy task"), l10n.N("Heavy task model"), l10n.N("Heavy task reasoning level")},
}

// limitOptions are the compaction token limits to pick from, with the
// current one even when Factory does not offer it.
func limitOptions(current int) []kit.Option {
	vals := append([]int{}, defaults.CompactionLimits...)
	if !containsInt(vals, current) {
		vals = append(vals, current)
	}
	sortInts(vals)
	opts := make([]kit.Option, len(vals))
	for i, v := range vals {
		opts[i] = kit.Option{Value: strconv.Itoa(v), Label: defaults.TokenLimitLabel(v)}
	}
	return opts
}

func containsInt(list []int, n int) bool {
	for _, x := range list {
		if x == n {
			return true
		}
	}
	return false
}

func sortInts(v []int) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}
