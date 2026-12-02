// Package scheduler runs active rules with robfig/cron in one configured time
// zone.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/atpanos/docktimer/internal/database"
	"github.com/atpanos/docktimer/internal/docker"
	"github.com/atpanos/docktimer/internal/rules"
	"github.com/robfig/cron/v3"
)

// Runner executes an action against a container or a Compose stack. Implemented
// by docker.Service.
type Runner interface {
	ExecuteTarget(ctx context.Context, action database.Action, targetType database.TargetType, ref string) ([]docker.Result, error)
}

// RuleSource loads active rules. Implemented by database.Store.
type RuleSource interface {
	ListEnabledRules(ctx context.Context) ([]database.Rule, error)
}

// LogSink stores execution logs. Implemented by logging.Service.
type LogSink interface {
	Record(ctx context.Context, l database.ExecutionLog) (database.ExecutionLog, error)
}

// Scheduler owns the cron instance and its rules.
type Scheduler struct {
	runner   Runner
	source   RuleSource
	logs     LogSink
	log      *slog.Logger
	timezone string

	mu      sync.RWMutex
	cron    *cron.Cron
	entries map[int64]cron.EntryID
	gen     map[int64]uint64
	seq     uint64
	next    map[int64]time.Time
	running map[int64]struct{}

	rootCtx context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	started bool
}

// New creates a scheduler that runs all rules in timezone.
func New(runner Runner, source RuleSource, logs LogSink, timezone string, log *slog.Logger) *Scheduler {
	if log == nil {
		log = slog.Default()
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		log.Warn("invalid scheduler timezone, falling back to UTC", "timezone", timezone, "error", err)
		timezone = "UTC"
		loc = time.UTC
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Scheduler{
		runner:   runner,
		source:   source,
		logs:     logs,
		log:      log,
		timezone: timezone,
		cron:     cron.New(cron.WithLocation(loc)),
		entries:  make(map[int64]cron.EntryID),
		gen:      make(map[int64]uint64),
		next:     make(map[int64]time.Time),
		running:  make(map[int64]struct{}),
		rootCtx:  ctx,
		cancel:   cancel,
	}
}

// Start loads all enabled rules and starts the cron instance.
func (s *Scheduler) Start(ctx context.Context) error {
	rulesList, err := s.source.ListEnabledRules(ctx)
	if err != nil {
		return fmt.Errorf("load rules: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("scheduler already started")
	}
	for _, r := range rulesList {
		if r.Timezone != "" && r.Timezone != s.timezone {
			s.log.Warn("rule time zone overridden by global setting",
				"rule_id", r.ID, "target", r.TargetName,
				"stored_timezone", r.Timezone, "timezone", s.timezone)
		}
		if err := s.addLocked(r); err != nil {
			s.log.Error("cannot schedule rule", "rule_id", r.ID, "error", err)
			continue
		}
	}
	s.cron.Start()
	s.started = true
	s.log.Info("scheduler started", "timezone", s.timezone)
	return nil
}

// Stop stops the cron instance and waits for running jobs.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		s.cancel()
		return
	}
	s.started = false
	s.mu.Unlock()

	stopped := make(chan struct{})
	go func() {
		<-s.cron.Stop().Done()
		s.wg.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(30 * time.Second):
		s.log.Warn("scheduler shutdown timed out")
	}
	s.cancel()
}

// Upsert adds, updates or removes a rule from the schedule. Disabled rules are
// removed from the schedule.
func (s *Scheduler) Upsert(r database.Rule) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeLocked(r.ID)
	if !r.Enabled {
		return
	}
	if err := s.addLocked(r); err != nil {
		s.log.Error("cannot schedule rule", "rule_id", r.ID, "error", err)
	}
}

// Remove deletes a rule from the schedule.
func (s *Scheduler) Remove(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeLocked(id)
}

// Next returns the next planned run for a rule.
func (s *Scheduler) Next(id int64) (time.Time, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.next[id]
	return t, ok
}

func (s *Scheduler) addLocked(r database.Rule) error {
	next, err := rules.NextRun(r.CronExpression, s.timezone, time.Now())
	if err != nil {
		return err
	}

	rule := r
	s.seq++
	gen := s.seq
	eid, err := s.cron.AddFunc(r.CronExpression, func() { s.job(rule, gen) })
	if err != nil {
		return err
	}
	s.entries[r.ID] = eid
	s.gen[r.ID] = gen
	s.next[r.ID] = next
	return nil
}

func (s *Scheduler) removeLocked(id int64) {
	if eid, ok := s.entries[id]; ok {
		s.cron.Remove(eid)
	}
	delete(s.entries, id)
	delete(s.gen, id)
	delete(s.next, id)
}

// advanceNextLocked refreshes the next run for the current registration only.
// A delayed completion from an older registration must not overwrite the
// schedule of a replacement rule.
func (s *Scheduler) advanceNextLocked(r database.Rule, gen uint64) {
	if gen == 0 || s.gen[r.ID] != gen {
		return
	}
	if next, err := rules.NextRun(r.CronExpression, s.timezone, time.Now()); err == nil {
		s.next[r.ID] = next
	}
}

func (s *Scheduler) job(r database.Rule, gen uint64) {
	targetType := r.TargetType
	if targetType == "" {
		targetType = database.TargetContainer
	}
	targetID, targetName := ruleTarget(r)

	s.mu.Lock()
	if _, busy := s.running[r.ID]; busy {
		// The dispatch still counts: move the displayed next run forward even
		// though this execution is skipped because the previous one is active.
		s.advanceNextLocked(r, gen)
		s.mu.Unlock()
		s.record(database.ExecutionLog{
			RuleID:        &r.ID,
			ContainerID:   targetID,
			ContainerName: targetName,
			Action:        r.Action,
			Trigger:       database.TriggerSchedule,
			Status:        database.StatusFailed,
			Message:       "Previous run was still active; this run was skipped.",
		})
		return
	}
	s.running[r.ID] = struct{}{}
	s.wg.Add(1)
	s.mu.Unlock()

	defer func() {
		if rec := recover(); rec != nil {
			s.log.Error("scheduled job panicked", "rule_id", r.ID, "panic", rec)
		}
		s.mu.Lock()
		delete(s.running, r.ID)
		s.advanceNextLocked(r, gen)
		s.mu.Unlock()
		s.wg.Done()
	}()

	ctx, cancel := context.WithTimeout(s.rootCtx, 10*time.Minute)
	defer cancel()

	results, err := s.runner.ExecuteTarget(ctx, r.Action, targetType, r.TargetRef)
	if len(results) == 0 {
		entry := database.ExecutionLog{
			RuleID:        &r.ID,
			ContainerID:   targetID,
			ContainerName: targetName,
			Action:        r.Action,
			Trigger:       database.TriggerSchedule,
			Status:        database.StatusSuccess,
		}
		if err != nil {
			entry.Status = database.StatusFailed
			entry.Message = err.Error()
		} else {
			entry.Message = "No matching containers."
		}
		s.record(entry)
		return
	}

	for i, res := range results {
		entry := database.ExecutionLog{
			RuleID:        &r.ID,
			ContainerID:   res.ContainerID,
			ContainerName: res.ContainerName,
			Action:        r.Action,
			Trigger:       database.TriggerSchedule,
			Status:        database.StatusSuccess,
			DurationMS:    res.Duration.Milliseconds(),
		}
		if res.Err != nil {
			entry.Status = database.StatusFailed
		}
		if targetType == database.TargetStack {
			prefix := fmt.Sprintf("stack %s (%d/%d)", r.TargetRef, i+1, len(results))
			switch {
			case res.Err != nil:
				entry.Message = prefix + ": " + res.Err.Error()
			case res.Message != "":
				entry.Message = prefix + ": " + res.Message
			default:
				entry.Message = prefix
			}
		} else {
			switch {
			case res.Err != nil:
				entry.Message = res.Err.Error()
			case res.Message != "":
				entry.Message = res.Message
			}
		}
		s.record(entry)
	}
}

// ruleTarget returns the log fields used when no member container is available
// (skipped run or an unresolved stack).
func ruleTarget(r database.Rule) (id, name string) {
	if r.TargetType == database.TargetStack {
		return "stack:" + r.TargetRef, r.TargetName
	}
	return r.TargetRef, r.TargetName
}

// record stores one log entry with a fresh deadline. The action context may
// already be expired after a timeout or shutdown, which must not drop the
// outcome from history. If the rule was deleted while the job was running, the
// dangling rule reference is dropped and the entry is retried.
func (s *Scheduler) record(entry database.ExecutionLog) {
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(s.rootCtx), 5*time.Second)
	defer cancel()
	ruleID := entry.RuleID
	if _, err := s.logs.Record(recordCtx, entry); err != nil {
		entry.RuleID = nil
		if _, retryErr := s.logs.Record(recordCtx, entry); retryErr != nil {
			s.log.Error("cannot record scheduled run", "rule_id", ruleID, "error", retryErr)
		}
	}
}
