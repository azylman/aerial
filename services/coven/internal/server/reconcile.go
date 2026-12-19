package server

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/coven/internal/store"
)

type reconcileOps struct {
	findNearest  func(ctx context.Context, emb []float32, limit int, minSim float64) ([]store.ScoredFact, error)
	insert       func(ctx context.Context, factText string, emb []float32) error
	update       func(ctx context.Context, id int64, factText string, emb []float32) error
	reinforce    func(ctx context.Context, id int64) error
	delete       func(ctx context.Context, id int64) error
	allowDelete  bool
	recordMetric bool
}

func factReconcileOps(s store.Store, agent, sourceThreadID string) reconcileOps {
	return reconcileOps{
		findNearest: s.FindNearestScoredFacts,
		insert: func(ctx context.Context, factText string, emb []float32) error {
			return insertCandidateFact(ctx, s, factText, emb, agent, sourceThreadID)
		},
		update:       s.UpdateFact,
		reinforce:    s.ReinforceFact,
		delete:       s.DeleteFact,
		allowDelete:  true,
		recordMetric: true,
	}
}

func entityFactReconcileOps(s store.Store, ef store.EntityFactUpsertInput, untrusted bool) reconcileOps {
	return reconcileOps{
		findNearest: func(ctx context.Context, emb []float32, limit int, minSim float64) ([]store.ScoredFact, error) {
			return s.FindNearestScoredEntityFacts(ctx, ef.EntityName, emb, limit, minSim)
		},
		insert: func(ctx context.Context, factText string, emb []float32) error {
			return insertEntityFact(ctx, s, ef, factText, emb)
		},
		update:       s.UpdateEntityFact,
		reinforce:    s.ReinforceEntityFact,
		delete:       s.DeleteEntityFact,
		allowDelete:  !untrusted,
		recordMetric: false,
	}
}

func applyReconcileDelete(ctx context.Context, ops reconcileOps, item ExtractedFactItem, validIDs map[int64]bool, dec ExtractedFactItem) error {
	if !ops.allowDelete {
		slog.InfoContext(ctx, "[Memory] tier 3 delete blocked for untrusted source (NOOP)", "fact_text", item.FactText)
		return nil
	}
	targetID := dec.DeleteID
	if targetID <= 0 {
		targetID = dec.SupersedesID
	}
	if !validIDs[targetID] {
		slog.InfoContext(ctx, "[Memory] tier 3 delete rejected: ID not in whitelisted neighbors (NOOP)", "fact_id", targetID)
		return nil
	}
	err := ops.delete(ctx, targetID)
	switch {
	case errors.Is(err, store.ErrFactNotFound):
		return nil // already deleted by a concurrent writer
	case err != nil:
		return oops.In(errDomain).Wrapf(err, "error deleting fact")
	}
	if ops.recordMetric {
		RecordFactStored("deleted")
	}
	return nil
}

func applyReconcileDecisionWithOps(ctx context.Context, ops reconcileOps, item ExtractedFactItem, emb []float32, neighbors []store.ScoredFact, dec ExtractedFactItem) error {
	validIDs := make(map[int64]bool, len(neighbors))
	for _, n := range neighbors {
		validIDs[n.Fact.ID] = true
	}

	action := strings.ToUpper(strings.TrimSpace(dec.Action))
	switch action {
	case actionDelete:
		return applyReconcileDelete(ctx, ops, item, validIDs, dec)
	case actionUpdate:
		targetID := dec.SupersedesID
		if targetID <= 0 {
			targetID = dec.DeleteID
		}
		if validIDs[targetID] {
			factText := dec.FactText
			if strings.TrimSpace(factText) == "" {
				factText = item.FactText
			}
			if err := ops.update(ctx, targetID, factText, emb); err != nil {
				return oops.In(errDomain).Wrapf(err, "error updating fact")
			}
			if ops.recordMetric {
				RecordFactStored("updated")
			}
			return nil
		}
		slog.InfoContext(ctx, "[Memory] tier 3 update rejected: ID not in whitelisted neighbors; falling back to ADD", "fact_id", targetID)
		return ops.insert(ctx, item.FactText, emb)
	case actionNoop:
		targetID := dec.SupersedesID
		if !validIDs[targetID] {
			targetID = neighbors[0].Fact.ID
		}
		if err := ops.reinforce(ctx, targetID); err != nil {
			return oops.In(errDomain).Wrapf(err, "error reinforcing NOOP fact")
		}
		if ops.recordMetric {
			RecordFactStored("reinforced")
		}
		return nil
	default: // "ADD" or fallback
		return ops.insert(ctx, item.FactText, emb)
	}
}

type factConnProvider interface {
	Conn(ctx context.Context) (*sql.Conn, error)
	DB() store.DBTX
	WithPinnedConn(conn *sql.Conn) store.Store
}

func rollbackConn(ctx context.Context, conn *sql.Conn) {
	if _, err := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK"); err != nil && !errors.Is(err, sql.ErrTxDone) {
		slog.DebugContext(ctx, "failed to rollback fact write transaction", "error", err)
	}
}

func runFactWriteTx(ctx context.Context, conn *sql.Conn, shouldClose bool, txStore store.Store, fn func(context.Context, store.Store) error) error {
	if shouldClose {
		defer httpkit.CloseWarn(conn, "fact write transaction connection")
	}
	if _, err := conn.ExecContext(ctx, "BEGIN"); err != nil {
		return oops.In(errDomain).Wrapf(err, "coven tx: begin fact write")
	}
	committed := false
	defer func() {
		if !committed {
			rollbackConn(ctx, conn)
		}
	}()
	if err := fn(ctx, txStore); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return oops.In(errDomain).Wrapf(err, "coven tx: commit fact write")
	}
	committed = true
	return nil
}

// withFactWriteTx runs fn in one short transaction on a pinned connection so a multi-row fact
// write (consolidation: insert merged facts, delete sources) commits or rolls back as a unit.
// It takes no global lock: per-thread extraction is serialized by the CovenThread Virtual Object,
// and cross-thread writes rely on Postgres row locks (UPDATE/DELETE lock only their rows).
// Stores without a pinnable connection run fn directly.
func withFactWriteTx(ctx context.Context, s store.Store, fn func(ctx context.Context, txStore store.Store) error) error {
	cp, ok := s.(factConnProvider)
	if !ok {
		return fn(ctx, s)
	}
	conn, err := cp.Conn(ctx)
	if errors.Is(err, store.ErrNoPinnedConn) {
		return fn(ctx, s)
	}
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "coven tx: acquire fact write connection")
	}
	if conn == nil {
		return oops.In(errDomain).Errorf("coven tx: acquire fact write connection: nil connection")
	}
	_, isPinnedConn := cp.DB().(*sql.Conn)
	return runFactWriteTx(ctx, conn, !isPinnedConn, cp.WithPinnedConn(conn), fn)
}

// reconcilePlan is the read-and-LLM half of candidate reconciliation: the candidate's
// embedding and, when the nearest neighbor sat in the tier-3 band, the LLM's decision.
type reconcilePlan struct {
	Admit     bool               `json:"admit,omitempty"`
	Embedding []float32          `json:"embedding,omitempty"`
	Decision  *ExtractedFactItem `json:"decision,omitempty"`
}

func planFactReconcile(ctx context.Context, ops reconcileOps, client store.OllamaClient, llmFunc LLMClientFunc, item ExtractedFactItem, agent string) (reconcilePlan, error) {
	if strings.EqualFold(strings.TrimSpace(item.Action), actionDelete) {
		return reconcilePlan{}, nil
	}
	if admit, _ := EvaluateCandidateAdmission(item); !admit {
		return reconcilePlan{}, nil
	}

	emb, err := client.GenerateEmbedding(ctx, item.FactText, false, 1)
	if err != nil {
		return reconcilePlan{}, oops.In(errDomain).Wrapf(err, "failed to generate embedding for candidate fact")
	}
	if len(emb) != store.ExpectedEmbeddingDim {
		return reconcilePlan{}, oops.In(errDomain).Errorf("candidate fact embedding dimension mismatch: got %d, want %d", len(emb), store.ExpectedEmbeddingDim)
	}

	return planFactReconcileWithEmbedding(ctx, ops, llmFunc, item, emb, agent)
}

func planFactReconcileWithEmbedding(ctx context.Context, ops reconcileOps, llmFunc LLMClientFunc, item ExtractedFactItem, emb []float32, agent string) (reconcilePlan, error) {
	neighbors, err := ops.findNearest(ctx, emb, 5, store.FactTier3MinSimilarity)
	if err != nil {
		return reconcilePlan{}, oops.In(errDomain).Wrapf(err, "FindNearestScoredFacts error")
	}
	plan := reconcilePlan{Admit: true, Embedding: emb}
	if len(neighbors) > 0 && neighbors[0].Score <= store.FactSemanticReinforceThreshold {
		dec := evaluateTier3CandidateDecision(ctx, llmFunc, item, neighbors, agent)
		plan.Decision = &dec
	}
	return plan, nil
}

// planCandidateReconcile admits the candidate, embeds it and, for tier-3 neighbors, asks the
// LLM for a decision. It writes nothing, so the LLM call never holds a transaction or lock.
func planCandidateReconcile(ctx context.Context, s store.Store, client store.OllamaClient, llmFunc LLMClientFunc, item ExtractedFactItem, agent string) (reconcilePlan, error) {
	if s == nil || client == nil {
		return reconcilePlan{}, oops.In(errDomain).Errorf("nil s or client")
	}
	return planFactReconcile(ctx, factReconcileOps(s, agent, ""), client, llmFunc, item, agent)
}

func writeFactReconcile(ctx context.Context, ops reconcileOps, item ExtractedFactItem, plan reconcilePlan) error {
	if !plan.Admit {
		return nil
	}
	emb := plan.Embedding
	neighbors, err := ops.findNearest(ctx, emb, 5, store.FactTier3MinSimilarity)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "FindNearestScoredFacts error")
	}

	switch {
	case len(neighbors) == 0: // Tier 1: maxSim < FactTier3MinSimilarity
		err = ops.insert(ctx, item.FactText, emb)
	case neighbors[0].Score > store.FactSemanticReinforceThreshold: // Tier 2
		if err = ops.reinforce(ctx, neighbors[0].Fact.ID); err == nil && ops.recordMetric {
			RecordFactStored("reinforced")
		}
	default: // Tier 3: FactTier3MinSimilarity <= score <= FactSemanticReinforceThreshold
		decision := ExtractedFactItem{Action: actionAdd, FactText: item.FactText}
		if plan.Decision != nil {
			decision = *plan.Decision
		}
		err = applyReconcileDecisionWithOps(ctx, ops, item, emb, neighbors, decision)
	}
	if errors.Is(err, store.ErrFactNotFound) {
		slog.InfoContext(ctx, "[Memory] reconcile target fact vanished concurrently; inserting candidate", "fact_text", item.FactText)
		return ops.insert(ctx, item.FactText, emb)
	}
	return err
}

// writeCandidateReconcile re-reads the neighbors and applies the plan with a single fact
// mutation. A neighbor that a concurrent writer deleted after planning is not an error:
// the candidate is inserted as a new fact instead (dropping it is worse than a near-duplicate,
// which dreaming consolidation merges later).
func writeCandidateReconcile(ctx context.Context, s store.Store, item ExtractedFactItem, plan reconcilePlan, agent string, sourceThreadID ...string) error {
	if !plan.Admit {
		return nil
	}
	if s == nil {
		return oops.In(errDomain).Errorf("nil s")
	}
	threadID := ""
	if len(sourceThreadID) > 0 {
		threadID = strings.TrimSpace(sourceThreadID[0])
	}
	return writeFactReconcile(ctx, factReconcileOps(s, agent, threadID), item, plan)
}

func embedEntityFactBestEffort(ctx context.Context, ollama store.OllamaClient, ef store.EntityFactUpsertInput) []float32 {
	if len(ef.Embedding) == store.ExpectedEmbeddingDim {
		return ef.Embedding
	}
	if ollama == nil {
		return nil
	}
	vec, err := ollama.GenerateEmbedding(ctx, ef.FactText, false, 1)
	if err != nil {
		slog.WarnContext(ctx, "[Memory] Failed to embed entity fact; storing without embedding", "entity", ef.EntityName, "error", err)
		return nil
	}
	if len(vec) != store.ExpectedEmbeddingDim {
		slog.WarnContext(ctx, "[Memory] Entity fact embedding has unexpected dimension; storing without embedding", "entity", ef.EntityName, "got_dim", len(vec), "expected_dim", store.ExpectedEmbeddingDim)
		return nil
	}
	return vec
}

func insertEntityFact(ctx context.Context, s store.Store, ef store.EntityFactUpsertInput, factText string, emb []float32) error {
	row := ef
	row.FactText = factText
	row.Embedding = emb
	// Pass UntrustedSource: true on the single-fact insert so resolveEntityID never
	// overwrites an existing entity's kind, summary, or source_agent with defaults.
	if err := s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Facts:           []store.EntityFactUpsertInput{row},
		UntrustedSource: true,
	}); err != nil {
		return oops.In(errDomain).Wrapf(err, "error inserting entity fact")
	}
	return nil
}

// reconcileEntityFact runs the shared 3-tier reconciliation engine for one entity fact.
// Embedding failures fail open by inserting with a nil embedding so exact-text dedup runs
// and nightly dream backfills embeddings. When untrusted is true, Tier 3 DELETE decisions
// are treated as NOOP so ambient sources cannot erase existing entity facts.
func reconcileEntityFact(ctx context.Context, s store.Store, ollama store.OllamaClient, llmFunc LLMClientFunc, ef store.EntityFactUpsertInput, agent string, untrusted bool) error {
	if s == nil {
		return oops.In(errDomain).Errorf("nil s")
	}
	ef.EntityName = strings.TrimSpace(ef.EntityName)
	ef.FactText = strings.TrimSpace(ef.FactText)
	if ef.EntityName == "" || ef.FactText == "" {
		return nil
	}
	item := ExtractedFactItem{FactText: ef.FactText}
	if admit, _ := EvaluateCandidateAdmission(item); !admit {
		return nil
	}
	emb := embedEntityFactBestEffort(ctx, ollama, ef)
	if emb == nil {
		return insertEntityFact(ctx, s, ef, ef.FactText, nil)
	}
	ops := entityFactReconcileOps(s, ef, untrusted)
	plan, err := planFactReconcileWithEmbedding(ctx, ops, llmFunc, item, emb, agent)
	if err != nil {
		return err
	}
	return writeFactReconcile(ctx, ops, item, plan)
}

func insertCandidateFact(ctx context.Context, s store.Store, factText string, emb []float32, agent, sourceThreadID string) error {
	var err error
	if strings.TrimSpace(sourceThreadID) != "" {
		_, err = s.InsertFactWithProvenance(ctx, factText, emb, agent, sourceThreadID, nil)
	} else {
		_, err = s.InsertFact(ctx, factText, emb, agent)
	}
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "error inserting fact")
	}
	RecordFactStored("inserted")
	return nil
}

func evaluateTier3CandidateDecision(ctx context.Context, llmFunc LLMClientFunc, item ExtractedFactItem, neighbors []store.ScoredFact, agent ...string) ExtractedFactItem {
	fallback := ExtractedFactItem{Action: actionAdd, FactText: item.FactText}
	if llmFunc == nil {
		return fallback
	}

	reconcilePrompt := buildCandidateReconcilePrompt(item, neighbors)
	reconcileAgent := ""
	if len(agent) > 0 {
		reconcileAgent = strings.TrimSpace(agent[0])
	}
	reconcileCtx := withLLMKey(ctx, "coven:reconcile:"+reconcileAgent+":"+hash16(item.FactText))
	resp, err := llmFunc(reconcileCtx, reconcilePrompt)
	if err != nil {
		slog.WarnContext(ctx, "[Memory] tier 3 reconciliation LLM error; falling back to ADD", "error", err)
		return fallback
	}

	decisionPayload, err := parseFactsJSON(resp)
	if err != nil || len(decisionPayload.Facts) == 0 {
		slog.WarnContext(ctx, "[Memory] tier 3 parse error; falling back to ADD", "error", err)
		return fallback
	}

	return decisionPayload.Facts[0]
}
