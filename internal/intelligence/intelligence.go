// Package intelligence computes Fleet Intelligence analytics (first-pass clean
// rate, cost per clean story, story-shape friction digests, learned candidate
// ranking) and manages recurrence-pruned, cross-project engineering memories.
package intelligence

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/store"
)

// MinTrustedSamples is the sample-size floor below which routing keeps static
// ordering and the UI displays a low-sample caution indicator.
const MinTrustedSamples = 5

// BucketStats aggregates delivery quality and real spend for one slice.
type BucketStats struct {
	Key             string  `json:"key"`
	Provider        string  `json:"provider,omitempty"`
	Discipline      string  `json:"discipline,omitempty"`
	ShapeKey        string  `json:"shape_key,omitempty"`
	Total           int     `json:"total"`
	Done            int     `json:"done"`
	FirstPassClean  int     `json:"first_pass_clean"`
	CleanRate       float64 `json:"clean_rate"` // 0..1
	Trusted         bool    `json:"trusted"`
	TotalCostUSD    float64 `json:"total_cost_usd"`
	AvgCostUSD      float64 `json:"avg_cost_usd"`
	AvgReviewRounds float64 `json:"avg_review_rounds"`
	AvgHealAttempts float64 `json:"avg_heal_attempts"`
	FrictionNote    string  `json:"friction_note,omitempty"`
}

// Report is the complete Fleet Intelligence snapshot rendered by the Insights view.
type Report struct {
	MinTrustedSamples int           `json:"min_trusted_samples"`
	TotalOutcomes     int           `json:"total_outcomes"`
	TotalDone         int           `json:"total_done"`
	FirstPassClean    int           `json:"first_pass_clean"`
	OverallCleanRate  float64       `json:"overall_clean_rate"`
	TotalCostUSD      float64       `json:"total_cost_usd"`
	CostPerCleanStory float64       `json:"cost_per_clean_story"`
	ByProviderDisc    []BucketStats `json:"by_provider_discipline"`
	ByProvider        []BucketStats `json:"by_provider"`
	ByShape           []BucketStats `json:"by_shape"`
}

type accum struct {
	provider   string
	discipline string
	shape      string
	total      int
	done       int
	clean      int
	cost       float64
	reviews    int
	heals      int
}

func (a *accum) toStats(key string) BucketStats {
	st := BucketStats{
		Key:            key,
		Provider:       a.provider,
		Discipline:     a.discipline,
		ShapeKey:       a.shape,
		Total:          a.total,
		Done:           a.done,
		FirstPassClean: a.clean,
		Trusted:        a.total >= MinTrustedSamples,
		TotalCostUSD:   a.cost,
	}
	if a.total > 0 {
		st.CleanRate = float64(a.clean) / float64(a.total)
		st.AvgCostUSD = a.cost / float64(a.total)
		st.AvgReviewRounds = float64(a.reviews) / float64(a.total)
		st.AvgHealAttempts = float64(a.heals) / float64(a.total)
	}
	return st
}

// BuildReport aggregates immutable story_outcomes rows into Fleet Intelligence metrics.
func BuildReport(outcomes []store.StoryOutcome) Report {
	rep := Report{
		MinTrustedSamples: MinTrustedSamples,
		TotalOutcomes:     len(outcomes),
		ByProviderDisc:    []BucketStats{},
		ByProvider:        []BucketStats{},
		ByShape:           []BucketStats{},
	}
	if len(outcomes) == 0 {
		return rep
	}

	byPD := make(map[string]*accum)
	byP := make(map[string]*accum)
	byS := make(map[string]*accum)

	add := func(m map[string]*accum, k, prov, disc, shape string, o store.StoryOutcome) {
		a, ok := m[k]
		if !ok {
			a = &accum{provider: prov, discipline: disc, shape: shape}
			m[k] = a
		}
		a.total++
		if o.TerminalStatus == "done" {
			a.done++
		}
		if o.FirstPassClean {
			a.clean++
		}
		a.cost += o.CostUSD
		a.reviews += o.ReviewRounds
		a.heals += o.HealAttempts
	}

	for _, o := range outcomes {
		if o.TerminalStatus == "done" {
			rep.TotalDone++
		}
		if o.FirstPassClean {
			rep.FirstPassClean++
		}
		rep.TotalCostUSD += o.CostUSD

		prov := o.AgentProvider
		if prov == "" {
			prov = "unknown"
		}
		disc := o.Discipline
		if disc == "" {
			disc = "general"
		}
		shape := o.ShapeKey
		if shape == "" {
			shape = disc
		}
		add(byPD, prov+"/"+disc, prov, disc, "", o)
		add(byP, prov, prov, "", "", o)
		add(byS, shape, "", "", shape, o)
	}

	rep.OverallCleanRate = float64(rep.FirstPassClean) / float64(rep.TotalOutcomes)
	if rep.FirstPassClean > 0 {
		rep.CostPerCleanStory = rep.TotalCostUSD / float64(rep.FirstPassClean)
	}

	for k, a := range byPD {
		rep.ByProviderDisc = append(rep.ByProviderDisc, a.toStats(k))
	}
	for k, a := range byP {
		rep.ByProvider = append(rep.ByProvider, a.toStats(k))
	}
	for k, a := range byS {
		st := a.toStats(k)
		if st.Trusted && st.CleanRate < 0.60 {
			st.FrictionNote = fmt.Sprintf("High rework friction (%.0f%% clean across %d stories) — split schema/UI changes into separate vertical stories.", st.CleanRate*100, st.Total)
		}
		rep.ByShape = append(rep.ByShape, st)
	}

	sortBuckets := func(list []BucketStats) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Trusted != list[j].Trusted {
				return list[i].Trusted
			}
			if list[i].CleanRate != list[j].CleanRate {
				return list[i].CleanRate > list[j].CleanRate
			}
			return list[i].Key < list[j].Key
		})
	}
	sortBuckets(rep.ByProviderDisc)
	sortBuckets(rep.ByProvider)
	// Shapes sorted lowest clean rate first so highest friction floats to top.
	sort.Slice(rep.ByShape, func(i, j int) bool {
		if rep.ByShape[i].Trusted != rep.ByShape[j].Trusted {
			return rep.ByShape[i].Trusted
		}
		if rep.ByShape[i].CleanRate != rep.ByShape[j].CleanRate {
			return rep.ByShape[i].CleanRate < rep.ByShape[j].CleanRate
		}
		return rep.ByShape[i].Key < rep.ByShape[j].Key
	})
	return rep
}

// RankAgents orders candidate agents by trusted observed clean rate for
// discipline (falling back to provider rollup, then preserving original order
// when untrusted). Tie-breaks toward lower average cost per story.
func RankAgents(candidates []store.Agent, discipline string, rep Report) []store.Agent {
	pdMap := make(map[string]BucketStats, len(rep.ByProviderDisc))
	for _, b := range rep.ByProviderDisc {
		pdMap[b.Key] = b
	}
	pMap := make(map[string]BucketStats, len(rep.ByProvider))
	for _, b := range rep.ByProvider {
		pMap[b.Key] = b
	}

	lookup := func(ag store.Agent) (BucketStats, bool) {
		if b, ok := pdMap[ag.Provider+"/"+discipline]; ok && b.Trusted {
			return b, true
		}
		if b, ok := pMap[ag.Provider]; ok && b.Trusted {
			return b, true
		}
		return BucketStats{}, false
	}

	out := append([]store.Agent(nil), candidates...)
	sort.SliceStable(out, func(i, j int) bool {
		bi, oki := lookup(out[i])
		bj, okj := lookup(out[j])
		if oki != okj {
			return oki
		}
		if !oki {
			return false
		}
		if bi.CleanRate != bj.CleanRate {
			return bi.CleanRate > bj.CleanRate
		}
		return bi.AvgCostUSD < bj.AvgCostUSD
	})
	return out
}

// RecordFailureLesson persists a lesson extracted from either a QA rejection or
// a merge-queue heal failure, automatically superseding any earlier effective
// lesson in the same (project, category) so ineffective advice is pruned.
func RecordFailureLesson(
	ctx context.Context,
	st *store.Store,
	projectID, issueID, sourceKind, category, filePattern, evidence, lesson string,
) (store.Memory, error) {
	lesson = strings.TrimSpace(lesson)
	if lesson == "" {
		return store.Memory{}, fmt.Errorf("intelligence: lesson cannot be empty")
	}
	category = strings.ToLower(strings.TrimSpace(category))
	if category == "" {
		category = "general"
	}
	newMem, err := st.CreateMemory(ctx, store.Memory{
		ID:            uuid.NewString(),
		ProjectID:     projectID,
		Scope:         "project",
		SourceIssueID: issueID,
		SourceKind:    sourceKind,
		Category:      category,
		FilePattern:   strings.TrimSpace(filePattern),
		ErrorEvidence: strings.TrimSpace(evidence),
		Lesson:        lesson,
		Effective:     true,
	})
	if err != nil {
		return store.Memory{}, err
	}

	// Recurrence pruning: supersede older effective lessons of the same category in this project.
	_ = st.SupersedeMemoriesByCategory(ctx, projectID, category, newMem.ID)
	return newMem, nil
}
