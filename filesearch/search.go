package filesearch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

const maxResults = 100

type Request struct {
	ID      uint64
	Query   string
	Refresh bool
}

type State uint8

const (
	StateDiscovering State = iota
	StateComplete
	StateLimited
	StateFailed
)

type Result struct {
	ID      uint64
	Matches []Match
	State   State
	Err     error
}

type searchCommand struct {
	request *Request
	cancel  bool
}

type Searcher struct {
	cwd          string
	canonicalCWD string
	home         string
	commands     chan searcherUpdate
	discoveries  chan fileDiscoveryUpdate
	matches      chan fileMatchUpdate
	results      chan Result
	stop         chan struct{}
	done         chan struct{}
	wait         sync.WaitGroup
	closeOnce    sync.Once
}

type searcherUpdate struct {
	ctx     context.Context
	command searchCommand
}

type fileDiscoveryUpdate struct {
	walk    *catalogWalk
	batch   []fileCandidate
	done    bool
	limited bool
	err     error
}

type fileMatchUpdate struct {
	generation uint64
	requestID  uint64
	matches    []Match
	state      State
	err        error
}

// fileSearchCatalog has the entries of a search scope. Until a first walk has
// finished they are those found so far, and after that those of the last walk that
// finished. It is discovering until a walk ends without being canceled.
type fileSearchCatalog struct {
	key      fileSearchKey
	entries  []fileCandidate
	finished bool
	state    State
	err      error
}

// catalogWalk is the discovery in progress for the catalog being searched.
type catalogWalk struct {
	catalog *fileSearchCatalog
	found   []fileCandidate
	cancel  context.CancelFunc
}

type activeFileSearch struct {
	ctx     context.Context
	request Request
	spec    fileSearchSpec
	catalog *fileSearchCatalog
}

func New(cwd string) *Searcher {
	canonicalCWD, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		canonicalCWD = cwd
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		home = filepath.Clean(home)
	}
	searcher := &Searcher{
		cwd:          filepath.Clean(cwd),
		canonicalCWD: filepath.Clean(canonicalCWD),
		home:         home,
		commands:     make(chan searcherUpdate, 1),
		discoveries:  make(chan fileDiscoveryUpdate, 64),
		matches:      make(chan fileMatchUpdate, 64),
		results:      make(chan Result, 64),
		stop:         make(chan struct{}),
		done:         make(chan struct{}),
	}
	go searcher.run()
	return searcher
}

func (s *Searcher) Search(ctx context.Context, request Request) {
	s.update(ctx, searchCommand{request: &request})
}

func (s *Searcher) Cancel() {
	s.update(context.Background(), searchCommand{cancel: true})
}

func (s *Searcher) Results() <-chan Result {
	return s.results
}

func (s *Searcher) update(ctx context.Context, command searchCommand) {
	update := searcherUpdate{ctx: ctx, command: command}
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stop:
			return
		default:
		}

		select {
		case s.commands <- update:
			return
		default:
		}

		select {
		case <-s.commands:
		default:
		}
	}
}

func (s *Searcher) Close() {
	s.closeOnce.Do(func() {
		close(s.stop)
		<-s.done
		s.wait.Wait()
	})
}

// searchLoop keeps the catalog of the project, and that of another scope only while
// it is being searched.
type searchLoop struct {
	searcher        *Searcher
	project         *fileSearchCatalog
	other           *fileSearchCatalog
	walk            *catalogWalk
	active          *activeFileSearch
	matchCancel     context.CancelFunc
	matchGeneration uint64
	pendingOutput   chan<- Result
	pendingResult   Result
	pendingDone     <-chan struct{}
}

func (s *Searcher) run() {
	defer close(s.done)
	defer close(s.results)

	loop := &searchLoop{
		searcher: s,
		project:  &fileSearchCatalog{key: fileSearchKey{directory: s.canonicalCWD, recursive: true}},
	}
	for {
		select {
		case update := <-s.commands:
			loop.clearPending()
			loop.handleCommand(update)

		case update := <-s.discoveries:
			rematch := loop.applyDiscovery(update)
			for range len(s.discoveries) {
				if loop.applyDiscovery(<-s.discoveries) {
					rematch = true
				}
			}
			if rematch {
				loop.startMatch()
			}

		case update := <-s.matches:
			loop.applyMatch(update)

		case loop.pendingOutput <- loop.pendingResult:
			loop.clearPending()

		case <-loop.pendingDone:
			loop.clearPending()

		case <-s.stop:
			loop.cancelActive()
			return
		}
	}
}

func (l *searchLoop) handleCommand(update searcherUpdate) {
	command := update.command
	if command.cancel {
		l.cancelActive()
	}
	if command.request == nil {
		return
	}

	spec, err := l.resolve(command.request.Query)
	if err != nil {
		l.cancelActive()
		l.publish(update.ctx, Result{ID: command.request.ID, State: StateFailed, Err: err})
		return
	}

	l.cancelMatch()
	catalog := l.open(spec.key())
	l.active = &activeFileSearch{ctx: update.ctx, request: *command.request, spec: spec, catalog: catalog}
	if command.request.Refresh || catalog.state == StateDiscovering && l.walk == nil {
		l.startWalk(update.ctx, spec, catalog)
	}
	l.startMatch()
}

// open returns the catalog of a scope and leaves the scope searched before it.
func (l *searchLoop) open(key fileSearchKey) *fileSearchCatalog {
	catalog := l.other
	switch {
	case key == l.project.key:
		catalog, l.other = l.project, nil
	case catalog == nil || catalog.key != key:
		catalog = &fileSearchCatalog{key: key}
		l.other = catalog
	}

	if l.walk != nil && l.walk.catalog != catalog {
		l.cancelWalk()
	}
	return catalog
}

func (l *searchLoop) resolve(query string) (fileSearchSpec, error) {
	if l.active != nil {
		if spec, ok := rescoreFileSearchSpec(l.active.spec, query); ok {
			return spec, nil
		}
	}
	return resolveFileSearchSpec(l.searcher.cwd, l.searcher.canonicalCWD, l.searcher.home, query)
}

func (l *searchLoop) startWalk(ctx context.Context, spec fileSearchSpec, catalog *fileSearchCatalog) {
	l.cancelWalk()
	catalog.state = StateDiscovering
	catalog.err = nil
	walkContext, cancel := context.WithCancel(ctx)
	walk := &catalogWalk{catalog: catalog, cancel: cancel}
	l.walk = walk

	s := l.searcher
	s.wait.Go(func() {
		defer cancel()

		emit := func(batch []fileCandidate) error {
			select {
			case s.discoveries <- fileDiscoveryUpdate{walk: walk, batch: batch}:
				return nil
			case <-walkContext.Done():
				return walkContext.Err()
			case <-s.stop:
				return context.Canceled
			}
		}
		limited, err := discoverFiles(walkContext, spec, emit)
		select {
		case s.discoveries <- fileDiscoveryUpdate{walk: walk, done: true, limited: limited, err: err}:
		case <-s.stop:
		}
	})
}

// applyDiscovery reports whether the results may have changed. Matching reads the
// entries while more are found, which is safe because those are only added after
// the ones it was given.
func (l *searchLoop) applyDiscovery(update fileDiscoveryUpdate) bool {
	if update.walk != l.walk {
		return false
	}

	catalog := l.walk.catalog
	l.walk.found = append(l.walk.found, update.batch...)
	if !catalog.finished {
		catalog.entries = l.walk.found
	}
	if !update.done {
		return !catalog.finished
	}

	switch {
	case errors.Is(update.err, context.Canceled):
	case update.err != nil:
		catalog.state = StateFailed
		catalog.err = update.err
	default:
		catalog.entries = l.walk.found
		catalog.finished = true
		catalog.state = StateComplete
		if update.limited {
			catalog.state = StateLimited
		}
	}
	l.walk = nil
	return true
}

func (l *searchLoop) startMatch() {
	l.cancelMatch()
	if l.active == nil {
		return
	}

	catalog := l.active.catalog
	candidates := catalog.entries
	state := catalog.state
	catalogErr := catalog.err
	requestID := l.active.request.ID
	spec := l.active.spec
	l.matchGeneration++
	generation := l.matchGeneration
	matchContext, cancel := context.WithCancel(l.active.ctx)
	l.matchCancel = cancel

	s := l.searcher
	s.wait.Go(func() {
		defer cancel()

		matches := rankFileCandidates(matchContext, s.canonicalCWD, spec, candidates)
		if matchContext.Err() != nil {
			return
		}
		update := fileMatchUpdate{generation: generation, requestID: requestID, matches: matches, state: state, err: catalogErr}
		select {
		case s.matches <- update:
		case <-matchContext.Done():
		case <-s.stop:
		}
	})
}

func (l *searchLoop) applyMatch(update fileMatchUpdate) {
	if l.active == nil || update.generation != l.matchGeneration || update.requestID != l.active.request.ID {
		return
	}
	l.publish(l.active.ctx, Result{ID: update.requestID, Matches: update.matches, State: update.state, Err: update.err})
}

func (l *searchLoop) publish(ctx context.Context, result Result) {
	if ctx.Err() != nil {
		return
	}
	l.pendingOutput = l.searcher.results
	l.pendingResult = result
	l.pendingDone = ctx.Done()
}

func (l *searchLoop) clearPending() {
	l.pendingOutput = nil
	l.pendingDone = nil
}

func (l *searchLoop) cancelMatch() {
	if l.matchCancel != nil {
		l.matchCancel()
		l.matchCancel = nil
	}
}

func (l *searchLoop) cancelActive() {
	l.cancelMatch()
	l.cancelWalk()
	l.active = nil
	l.other = nil
}

func (l *searchLoop) cancelWalk() {
	if l.walk != nil {
		l.walk.cancel()
		l.walk = nil
	}
}
