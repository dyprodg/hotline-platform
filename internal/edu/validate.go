package edu

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// IssueSeverity says whether an issue blocks a pack.
type IssueSeverity string

// Issue severities. A pack with an error is not saved; a warning is advice.
const (
	IssueError   IssueSeverity = "error"
	IssueWarning IssueSeverity = "warning"
)

// IssueCode is the machine-readable kind of an issue.
type IssueCode string

// Issue codes, documented in docs/edu-pack-spec.md.
const (
	CodeSchemaVersion      IssueCode = "schema_version"
	CodeNotSynthetic       IssueCode = "not_synthetic"
	CodeRequired           IssueCode = "required"
	CodeInvalidFormat      IssueCode = "invalid_format"
	CodeInvalidEnum        IssueCode = "invalid_enum"
	CodeOutOfRange         IssueCode = "out_of_range"
	CodeMissingTranslation IssueCode = "missing_translation"
	CodeDuplicateID        IssueCode = "duplicate_id"
	CodeUnknownRef         IssueCode = "unknown_ref"
	CodeCorrectIndex       IssueCode = "correct_index"
	CodeWeightSum          IssueCode = "weight_sum"
	CodeInvalidScript      IssueCode = "invalid_script"
	CodeInvalidStep        IssueCode = "invalid_step"
	CodeBossLock           IssueCode = "boss_lock"
	CodeBossUnreachable    IssueCode = "boss_unreachable"
)

// ValidationIssue is one finding. Path points into the JSON document, e.g.
// scenarios[2].turns[0].expected_action.
type ValidationIssue struct {
	Severity IssueSeverity `json:"severity"`
	Code     IssueCode     `json:"code"`
	Path     string        `json:"path"`
	Message  string        `json:"message"`
}

// ValidationError carries the issues that kept a pack from being saved. It
// matches ErrInvalid.
type ValidationError struct{ Issues []ValidationIssue }

func (e *ValidationError) Error() string {
	first := e.Issues[0]
	s := fmt.Sprintf("invalid pack: %s: %s (%s)", first.Path, first.Message, first.Code)
	if n := len(e.Issues) - 1; n > 0 {
		s += fmt.Sprintf(" and %d more", n)
	}
	return s
}

// Unwrap makes errors.Is(err, ErrInvalid) true.
func (e *ValidationError) Unwrap() error { return ErrInvalid }

// checkPack returns a *ValidationError when the pack has a blocking issue.
func checkPack(p Pack) error {
	issues := slices.DeleteFunc(ValidatePack(p), func(i ValidationIssue) bool { return i.Severity != IssueError })
	if len(issues) == 0 {
		return nil
	}
	return &ValidationError{Issues: issues}
}

// ValidatePack checks a pack completely and returns every issue in a stable
// order; an empty result means the pack is ready to use. Severity tells
// blocking errors from warnings.
//
// It cannot tell real people from invented ones: Pack.Synthetic is a
// statement of the author, not a finding.
func ValidatePack(p Pack) []ValidationIssue {
	v := &validator{pack: p}
	for _, l := range p.Languages {
		if validEnum(l) && !slices.Contains(v.langs, l) {
			v.langs = append(v.langs, l)
		}
	}
	v.structure(reflect.ValueOf(p), fieldRule{}, "")
	v.header()
	v.index()
	v.catalog()
	v.modules()
	v.scenarios()
	v.quests()
	return v.issues
}

type validator struct {
	pack   Pack
	langs  []Language
	issues []ValidationIssue

	products, policies, personas, rubrics, wbts map[string]bool

	tempers       map[Temper]bool
	actions       map[string]CRMAction
	scenariosByID map[string]Scenario
}

func (v *validator) add(code IssueCode, path, format string, args ...any) {
	v.issues = append(v.issues, ValidationIssue{Severity: IssueError, Code: code, Path: path, Message: fmt.Sprintf(format, args...)})
}

// structure checks everything the field tags and types say: required
// values, formats, enums, ranges and translations.
func (v *validator) structure(x reflect.Value, r fieldRule, path string) {
	if r.constant != "" || (r.optional && x.IsZero()) {
		return // header checks the constants
	}
	switch val := x.Interface().(type) {
	case Text:
		v.text(val, path)
		return
	case Keywords:
		v.keywords(val, path)
		return
	case enum:
		switch {
		case x.String() == "":
			v.add(CodeRequired, path, "must be set to one of %s", strings.Join(val.values(), ", "))
		case !slices.Contains(val.values(), x.String()):
			v.add(CodeInvalidEnum, path, "%q is not one of %s", x.String(), strings.Join(val.values(), ", "))
		}
		return
	}
	//exhaustive:ignore
	switch x.Kind() {
	case reflect.Struct:
		for f, value := range x.Fields() {
			fr := ruleOf(f)
			v.structure(value, fr, strings.TrimPrefix(path+"."+fr.name, "."))
		}
	case reflect.Slice:
		if x.Len() == 0 {
			v.add(CodeRequired, path, "must not be empty")
			return
		}
		v.between(x.Len(), r, path, "number of entries")
		for i := range x.Len() {
			v.structure(x.Index(i), fieldRule{pattern: r.pattern}, at(path, i))
		}
	case reflect.Int:
		v.between(int(x.Int()), r, path, "value")
	case reflect.String:
		s := x.String()
		switch {
		case strings.TrimSpace(s) == "":
			v.add(CodeRequired, path, "must not be empty")
		case r.pattern != "" && !patterns[r.pattern].MatchString(s):
			v.add(CodeInvalidFormat, path, "%q does not match %s", s, patterns[r.pattern])
		case utf8.RuneCountInString(s) > maxStringLen:
			v.add(CodeOutOfRange, path, "is longer than %d characters", maxStringLen)
		}
	}
}

func (v *validator) between(n int, r fieldRule, path, what string) {
	if r.min != nil && n < *r.min {
		v.add(CodeOutOfRange, path, "%s %d is below the minimum %d", what, n, *r.min)
	}
	if r.max != nil && n > *r.max {
		v.add(CodeOutOfRange, path, "%s %d is above the maximum %d", what, n, *r.max)
	}
}

func (v *validator) text(t Text, path string) {
	for _, l := range v.langs {
		s := t.In(l)
		if strings.TrimSpace(s) == "" {
			v.add(CodeMissingTranslation, path+"."+string(l), "text is missing in %q", l)
		} else if utf8.RuneCountInString(s) > maxTextLen {
			v.add(CodeOutOfRange, path+"."+string(l), "is longer than %d characters", maxTextLen)
		}
	}
}

func (v *validator) keywords(k Keywords, path string) {
	for _, l := range v.langs {
		stems := k.In(l)
		if len(stems) == 0 {
			v.add(CodeMissingTranslation, path+"."+string(l), "keywords are missing in %q", l)
		}
		for i, s := range stems {
			if n := utf8.RuneCountInString(strings.TrimSpace(s)); n < minKeywordLen || n > maxStringLen {
				v.add(CodeOutOfRange, at(path+"."+string(l), i), "a keyword needs %d to %d characters", minKeywordLen, maxStringLen)
			}
		}
	}
}

func (v *validator) header() {
	p := v.pack
	if p.SchemaVersion != SchemaVersion {
		v.add(CodeSchemaVersion, "schema_version", "%q is not supported, want %q", p.SchemaVersion, SchemaVersion)
	}
	if !p.Synthetic {
		v.add(CodeNotSynthetic, "synthetic", "must be true: a pack may only contain invented people and accounts")
	}
	unique(v, "languages", "", p.Languages, func(l Language) string { return string(l) })
	if validEnum(p.DefaultLanguage) && !slices.Contains(p.Languages, p.DefaultLanguage) {
		v.add(CodeUnknownRef, "default_language", "%q is not in languages", p.DefaultLanguage)
	}
}

func at(path string, i int) string { return fmt.Sprintf("%s[%d]", path, i) }

// unique reports repeated ids of a list and returns the set of ids.
func unique[T any](v *validator, path, field string, items []T, id func(T) string) map[string]bool {
	seen := make(map[string]bool, len(items))
	for i, item := range items {
		k := id(item)
		if k != "" && seen[k] {
			v.add(CodeDuplicateID, strings.TrimSuffix(at(path, i)+"."+field, "."), "%q is used more than once", k)
		}
		seen[k] = true
	}
	return seen
}

// index collects the ids of every collection.
func (v *validator) index() {
	p := v.pack
	v.products = unique(v, "products", "id", p.Products, func(x Product) string { return x.ID })
	v.policies = unique(v, "policies", "id", p.Policies, func(x Policy) string { return x.ID })
	v.personas = unique(v, "personas", "id", p.Personas, func(x Persona) string { return x.ID })
	v.rubrics = unique(v, "qa_rubrics", "id", p.QARubrics, func(x QARubric) string { return x.ID })
	v.wbts = unique(v, "wbt_modules", "id", p.WBTModules, func(x WBTModule) string { return x.ID })
	unique(v, "actions", "code", p.Actions, func(x CRMAction) string { return x.Code })
	unique(v, "scenarios", "id", p.Scenarios, func(x Scenario) string { return x.ID })
	unique(v, "quests", "id", p.Quests, func(x Quest) string { return x.ID })
	unique(v, "temper_profiles", "temper", p.TemperProfiles, func(x TemperProfile) string { return string(x.Temper) })

	v.actions = map[string]CRMAction{}
	for _, a := range p.Actions {
		v.actions[a.Code] = a
	}
	v.scenariosByID = map[string]Scenario{}
	for _, s := range p.Scenarios {
		v.scenariosByID[s.ID] = s
	}
	v.tempers = map[Temper]bool{}
	for _, t := range p.TemperProfiles {
		v.tempers[t.Temper] = true
	}
}

// ref checks one reference. An empty one is reported by structure.
func (v *validator) ref(known bool, path, kind, id string) {
	if id != "" && !known {
		v.add(CodeUnknownRef, path, "%s %q does not exist in the pack", kind, id)
	}
}

func (v *validator) refs(known map[string]bool, path, kind string, ids []string) {
	unique(v, path, "", ids, func(s string) string { return s })
	for i, id := range ids {
		v.ref(known[id], at(path, i), kind, id)
	}
}

func (v *validator) actionRefs(path string, codes []string) {
	unique(v, path, "", codes, func(s string) string { return s })
	for i, c := range codes {
		_, ok := v.actions[c]
		v.ref(ok, at(path, i), "action", c)
	}
}

// catalog checks products, actions, personas and rubrics.
func (v *validator) catalog() {
	for i, p := range v.pack.Products {
		v.refs(v.policies, at("products", i)+".policy_ids", "policy", p.PolicyIDs)
	}
	for i, a := range v.pack.Actions {
		path := at("actions", i) + ".requires_actions"
		v.actionRefs(path, a.RequiresActions)
		if a.Code != "" && slices.Contains(a.RequiresActions, a.Code) {
			v.add(CodeInvalidScript, path, "action %q requires itself", a.Code)
		}
	}
	for i, p := range v.pack.Personas {
		path := at("personas", i)
		if validEnum(p.Temper) {
			v.ref(v.tempers[p.Temper], path+".temper", "temper profile", string(p.Temper))
		}
		if validEnum(p.Language) && !slices.Contains(v.langs, p.Language) {
			v.add(CodeUnknownRef, path+".language", "%q is not in languages of the pack", p.Language)
		}
	}
	for i, r := range v.pack.QARubrics {
		path := at("qa_rubrics", i) + ".criteria"
		unique(v, path, "id", r.Criteria, func(c RubricCriterion) string { return c.ID })
		unique(v, path, "metric", r.Criteria, func(c RubricCriterion) string { return string(c.Metric) })
		sum := 0
		for _, c := range r.Criteria {
			sum += c.Weight
		}
		v.sum100(sum, path, "weight")
	}
}

func (v *validator) sum100(sum int, path, field string) {
	if sum != 100 {
		v.add(CodeWeightSum, path, "%s values add up to %d, want 100", field, sum)
	}
}

func (v *validator) modules() {
	for i, m := range v.pack.WBTModules {
		path := at("wbt_modules", i)
		v.refs(v.products, path+".product_ids", "product", m.ProductIDs)
		v.refs(v.policies, path+".policy_ids", "policy", m.PolicyIDs)
		unique(v, path+".cards", "id", m.Cards, func(c WBTCard) string { return c.ID })
		unique(v, path+".quiz", "id", m.Quiz, func(q QuizQuestion) string { return q.ID })
		for j, q := range m.Quiz {
			if q.CorrectIndex < 0 || q.CorrectIndex >= len(q.Options) {
				v.add(CodeCorrectIndex, at(path+".quiz", j)+".correct_index", "%d does not point at one of the %d options", q.CorrectIndex, len(q.Options))
			}
		}
	}
}

func (v *validator) scenarios() {
	for i, s := range v.pack.Scenarios {
		path := at("scenarios", i)
		v.ref(v.personas[s.PersonaID], path+".persona_id", "persona", s.PersonaID)
		v.ref(v.rubrics[s.RubricID], path+".rubric_id", "rubric", s.RubricID)
		v.refs(v.products, path+".product_ids", "product", s.ProductIDs)
		v.refs(v.policies, path+".policy_ids", "policy", s.PolicyIDs)
		v.refs(v.wbts, path+".wbt_ids", "WBT module", s.WBTIDs)
		v.actionRefs(path+".forbidden_actions", s.ForbiddenActions)
		if len(s.ForbiddenActions) > 0 && s.ViolationReply == (Text{}) {
			v.add(CodeRequired, path+".violation_reply", "must be set when forbidden_actions is used")
		}
		v.script(s, path+".turns")
	}
}

// script checks that a learner who does what the turns expect gets through
// the call without a violation.
func (v *validator) script(s Scenario, path string) {
	unique(v, path, "id", s.Turns, func(t ScenarioTurn) string { return t.ID })
	done := map[string]bool{}
	for i, t := range s.Turns {
		path := at(path, i)
		if t.ExpectedAction == "" {
			if t.Keywords.IsZero() {
				v.add(CodeInvalidScript, path, "needs expected_action, keywords or both")
			}
			continue
		}
		path += ".expected_action"
		a, ok := v.actions[t.ExpectedAction]
		v.ref(ok, path, "action", t.ExpectedAction)
		if slices.Contains(s.ForbiddenActions, t.ExpectedAction) {
			v.add(CodeInvalidScript, path, "%q is also a forbidden action of the scenario", t.ExpectedAction)
		}
		for _, r := range a.RequiresActions {
			if !done[r] {
				v.add(CodeInvalidScript, path, "%q requires %q, which no earlier turn expects", t.ExpectedAction, r)
			}
		}
		done[t.ExpectedAction] = true
	}
}

func (v *validator) quests() {
	final := map[string]bool{}
	for i, q := range v.pack.Quests {
		path := at("quests", i)
		v.refs(v.products, path+".product_ids", "product", q.ProductIDs)
		unique(v, path+".steps", "id", q.Steps, func(s QuestStep) string { return s.ID })
		sum := 0
		for j, s := range q.Steps {
			sum += s.MasteryWeight
			v.step(s, at(path+".steps", j))
			if s.Kind == StepBossCall {
				final[s.ScenarioID] = true
			}
			if last := j == len(q.Steps)-1; last != (s.Kind == StepBossCall) {
				v.add(CodeBossLock, at(path+".steps", j)+".kind", "the last step of a quest, and only the last, must be a boss_call")
			}
		}
		v.sum100(sum, path+".steps", "mastery_weight")
		v.bossUnlock(q, path+".boss_unlock")
	}
	practice := false
	for i, s := range v.pack.Scenarios {
		if s.Difficulty != DifficultyBoss {
			practice = true
		} else if !final[s.ID] {
			v.issues = append(v.issues, ValidationIssue{Severity: IssueWarning, Code: CodeBossUnreachable, Path: at("scenarios", i) + ".difficulty",
				Message: "no quest ends in this boss call, so it can never be unlocked"})
		}
	}
	if !practice && len(v.pack.Scenarios) > 0 {
		v.add(CodeBossLock, "scenarios", "every call is a locked boss call; at least one must be open from the start")
	}
}

func (v *validator) step(s QuestStep, path string) {
	switch s.Kind {
	case StepWBT:
		if s.WBTID == "" || s.ScenarioID != "" || s.MinScore != 0 {
			v.add(CodeInvalidStep, path, "a wbt step has a wbt_id and neither scenario_id nor min_score")
		}
		v.ref(v.wbts[s.WBTID], path+".wbt_id", "WBT module", s.WBTID)
	case StepScenario, StepBossCall:
		if s.ScenarioID == "" || s.WBTID != "" {
			v.add(CodeInvalidStep, path, "a %s step has a scenario_id and no wbt_id", s.Kind)
		}
		scn, ok := v.scenariosByID[s.ScenarioID]
		v.ref(ok, path+".scenario_id", "scenario", s.ScenarioID)
		if ok && (scn.Difficulty == DifficultyBoss) != (s.Kind == StepBossCall) {
			v.add(CodeInvalidStep, path+".scenario_id", "a %s step cannot use a scenario of difficulty %q", s.Kind, scn.Difficulty)
		}
	}
}

// bossUnlock checks that the boss call is locked at first and that the
// other steps can open it.
func (v *validator) bossUnlock(q Quest, path string) {
	open := map[string]bool{}
	reachable := 0
	for _, s := range q.Steps {
		if s.Kind != StepBossCall {
			open[s.ID] = true
			reachable += s.MasteryWeight
		}
	}
	unique(v, path+".required_step_ids", "", q.BossUnlock.RequiredStepIDs, func(s string) string { return s })
	for i, id := range q.BossUnlock.RequiredStepIDs {
		if !open[id] {
			v.add(CodeBossLock, at(path+".required_step_ids", i), "%q is not a step before the boss call", id)
		}
	}
	if q.BossUnlock.MinMastery > reachable {
		v.add(CodeBossLock, path+".min_mastery", "%d is out of reach: the steps before the boss call add up to %d", q.BossUnlock.MinMastery, reachable)
	}
}
