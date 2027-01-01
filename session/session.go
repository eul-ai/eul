package session

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/sandbox"
	"github.com/eul-ai/eul/skill"
)

const previousTurnNotice = "Previous session ended during an active turn; tool side effects may remain"

type UpdateKind uint8

const (
	UpdateEvent UpdateKind = iota
	// UpdateDelivered reports that a queued prompt joined the conversation.
	UpdateDelivered
	UpdateBackground
	UpdatePermissions
	UpdateSettled
)

// Update reports a change to the UI. Any update may follow transcript
// changes, which Sync picks up.
type Update struct {
	Kind       UpdateKind
	Event      agent.Event
	Background background.Status
	Err        error
}

type Config struct {
	Handle        *Handle
	Store         *Store
	History       *History
	AgentSettings *agent.Settings
	Goal          *agent.Goal
	Model         backend.ModelMetadata
	Usage         func(context.Context) (backend.AccountUsage, error)
	Skills        []skill.Skill
	Warnings      []string
	Prompt        string
	// Review is nil when nothing needs access.
	Review       Review
	AutoMode     bool
	SaveAutoMode func(enabled bool) error
}

// Info describes the session as it was opened.
type Info struct {
	ID            string
	Model         backend.ModelMetadata
	ContextTokens int64
	Skills        []skill.Skill
	History       []string
	Draft         Draft
	Prompt        string
	Sandboxed     bool
}

// Session owns a conversation: it runs its turns, queues the prompts sent
// while a turn runs, and saves the transcript with the agent and background
// state. mu guards the transcript, the draft, the turn and the permission
// requests. saveMu serializes saves so that they reach the disk in the
// order they were taken, without holding mu while writing. Updates are
// never sent while holding either.
//
// queue holds the prompts sent during a turn that the model has not
// received. queued, if set, is closed when the next one arrives.
type Session struct {
	info          Info
	settings      Settings
	handle        *Handle
	store         *Store
	history       *History
	agentSettings *agent.Settings
	goal          *agent.Goal
	usage         func(context.Context) (backend.AccountUsage, error)
	review        Review
	saveAutoMode  func(bool) error
	engine        *agent.Engine
	background    *background.Manager
	updates       chan Update
	closing       chan struct{}
	workers       sync.WaitGroup

	saveMu sync.Mutex

	mu          sync.Mutex
	transcript  Transcript
	draft       Draft
	running     bool
	interrupted bool
	cancel      context.CancelFunc
	queue       []agent.Content
	queued      chan struct{}
	permissions []*PermissionRequest
	allowed     sandbox.AccessRequest // for the rest of the session
	autoMode    bool
	denied      bool // the user denied access since their last prompt
}

// New opens a session around a stored conversation. The engine and background
// jobs that Start hands it may already refer to its Authorize,
// SaveCheckpoint and queued prompts.
func New(config Config) (*Session, error) {
	record := config.Handle.Record()
	history, err := config.History.Load(record.ID)
	if err != nil {
		return nil, fmt.Errorf("load message history: %w", err)
	}

	s := &Session{
		info: Info{
			ID:            record.ID,
			Model:         config.Model,
			ContextTokens: record.Agent.ContextUsage.TotalTokens,
			Skills:        config.Skills,
			History:       history,
			Draft:         record.Draft,
			Prompt:        config.Prompt,
			Sandboxed:     config.Review != nil,
		},
		settings:      record.Settings,
		handle:        config.Handle,
		store:         config.Store,
		history:       config.History,
		agentSettings: config.AgentSettings,
		goal:          config.Goal,
		usage:         config.Usage,
		review:        config.Review,
		saveAutoMode:  config.SaveAutoMode,
		autoMode:      config.AutoMode,
		updates:       make(chan Update, 256),
		closing:       make(chan struct{}),
		transcript:    restoreTranscript(record.Transcript),
		draft:         record.Draft,
	}
	if record.Active {
		s.transcript.Append(EntryNotice, previousTurnNotice)
	}
	for _, warning := range config.Warnings {
		s.transcript.Append(EntryNotice, warning)
	}
	return s, nil
}

func (s *Session) Start(engine *agent.Engine, jobs *background.Manager) {
	s.engine = engine
	s.background = jobs
	s.workers.Go(s.watchBackground)
}

func (s *Session) Info() Info {
	return s.info
}

func (s *Session) Settings() Settings {
	settings := s.settings
	settings.ThinkingLevel, settings.FastMode = s.agentSettings.Snapshot()
	return settings
}

func (s *Session) SetThinkingLevel(level agent.ThinkingLevel) error {
	return s.agentSettings.SetThinkingLevel(level)
}

func (s *Session) SetFastMode(enabled bool) {
	s.agentSettings.SetFastMode(enabled)
}

// AutoMode reports whether requests for access are reviewed before the user is
// asked.
func (s *Session) AutoMode() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.autoMode
}

// SetAutoMode also applies to later sessions.
func (s *Session) SetAutoMode(enabled bool) error {
	if err := s.saveAutoMode(enabled); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.autoMode = enabled
	return nil
}

func (s *Session) Goal() (agent.GoalState, bool) {
	return s.goal.State()
}

func (s *Session) SetGoal(objective string) error {
	return s.goal.Set(objective)
}

func (s *Session) ClearGoal() {
	s.goal.Clear()
}

// Remember adds a prompt to the message history.
func (s *Session) Remember(prompt string) error {
	return s.history.Append(s.info.ID, prompt)
}

// Sessions lists the other sessions in the working directory.
func (s *Session) Sessions() ([]Summary, error) {
	return s.store.list(s.settings.WorkingDirectory)
}

func (s *Session) Usage(ctx context.Context) (backend.AccountUsage, error) {
	return s.usage(ctx)
}

func (s *Session) Updates() <-chan Update {
	return s.updates
}

func (s *Session) Sync(entries []Entry) ([]Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transcript.Sync(entries)
}

func (s *Session) Append(kind EntryKind, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.transcript.Append(kind, text)
}

func (s *Session) SetDraft(draft Draft) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.draft = draft
}

func (s *Session) SaveDraft(draft Draft) error {
	s.SetDraft(draft)
	agentCheckpoint, err := s.engine.Checkpoint()
	if err != nil {
		return err
	}
	return s.save(agentCheckpoint, false)
}

func (s *Session) Close() error {
	s.mu.Lock()
	if s.running {
		s.interrupted = true
		s.cancel()
	}
	s.mu.Unlock()
	close(s.closing)
	s.workers.Wait()
	s.background.Close()

	agentCheckpoint, err := s.engine.Checkpoint()
	if err == nil {
		err = s.save(agentCheckpoint, false)
	}
	return errors.Join(err, s.handle.Close())
}

func (s *Session) publish(update Update) {
	select {
	case s.updates <- update:
	case <-s.closing:
	}
}

func (s *Session) watchBackground() {
	changes := s.background.Changes()
	s.publish(s.backgroundUpdate())
	for {
		select {
		case <-changes:
			changes = s.background.Changes()
			update := s.backgroundUpdate()
			s.saveIdle()
			s.publish(update)
		case <-s.closing:
			return
		}
	}
}

// SaveCheckpoint saves the session during a turn.
func (s *Session) SaveCheckpoint(checkpoint agent.Checkpoint) error {
	return s.save(checkpoint, true)
}

func (s *Session) saveActive() error {
	agentCheckpoint, err := s.engine.Checkpoint()
	if err != nil {
		return err
	}
	return s.SaveCheckpoint(agentCheckpoint)
}

func (s *Session) save(agentCheckpoint agent.Checkpoint, active bool) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	return s.saveLocked(agentCheckpoint, active)
}

// backgroundUpdate also adds the jobs that finished to the transcript.
func (s *Session) backgroundUpdate() Update {
	status := s.background.Snapshot()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, completion := range status.PendingCompletions {
		s.transcript.addFinishedJob(completion)
	}
	return Update{Kind: UpdateBackground, Background: status}
}

// saveIdle persists background changes between turns. Its errors are not
// reported, because every later save rewrites the whole session.
func (s *Session) saveIdle() {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	record := s.handle.Record()
	if record.Active {
		return
	}
	_ = s.saveLocked(record.Agent, false)
}

func (s *Session) saveLocked(agentCheckpoint agent.Checkpoint, active bool) error {
	s.mu.Lock()
	draft := s.draft
	draft.QueuedInputs = queuedInputs(s.queue)
	next := state{Agent: agentCheckpoint, Transcript: s.transcript.persisted(), Draft: draft}
	s.mu.Unlock()

	next.Background = s.background.Checkpoint()
	thinkingLevel, fastMode := s.agentSettings.Snapshot()
	return s.handle.save(next, active, thinkingLevel, fastMode)
}
