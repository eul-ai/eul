package terminal

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/terminal/keys"
)

// KeySource tells where the API key of a provider comes from.
type KeySource uint8

const (
	KeyMissing KeySource = iota
	KeySaved
	KeyFromEnvironment
)

// Setup is what the setup screen offers, and how it applies what is chosen.
type Setup struct {
	Providers []backend.Backend
	// Provider and Models are the choices so far. Models has one for each provider.
	Provider string
	Models   map[string]string

	FindKey func(context.Context, backend.Backend) (KeySource, error)
	// Connect opens a provider and saves apiKey when it works. Without an apiKey
	// it uses the one that FindKey found, or signs in at the URL it presents.
	Connect func(ctx context.Context, selected backend.Backend, apiKey string, presentURL func(string)) (*backend.Runtime, error)
	Save    func(selected backend.Backend, model string, runtime *backend.Runtime) error
}

type setupStep uint8

const (
	setupStepProvider setupStep = iota
	setupStepKey
	setupStepModel
)

type setupResult uint8

const (
	setupUnfinished setupResult = iota
	setupCanceled
	setupSaved
)

// setupScreen asks for a provider, its API key and a model.
type setupScreen struct {
	setup     Setup
	step      setupStep
	providers pickerList[backend.Backend]
	key       editor
	keySource KeySource
	filter    editor
	models    pickerList[string]
	runtime   *backend.Runtime
	err       error

	// updates carries what a running operation changes on the screen. It is nil
	// when there is none.
	updates  chan func()
	cancel   context.CancelFunc
	activity string
	loginURL string
	spinner  int
}

// newSetupScreen shows reason, if there is one, as the cause to be here.
func newSetupScreen(setup Setup, reason error) *setupScreen {
	return &setupScreen{
		setup: setup,
		providers: pickerList[backend.Backend]{
			items: setup.Providers,
			selected: max(0, slices.IndexFunc(setup.Providers, func(provider backend.Backend) bool {
				return provider.ID == setup.Provider
			})),
		},
		err: reason,
	}
}

// start runs an operation next to the screen. Its updates are lost once it is
// stopped, so there is room for all of them.
func (s *setupScreen) start(ctx context.Context, activity string, operation func(context.Context, chan<- func())) {
	const maxUpdates = 2

	ctx, s.cancel = context.WithCancel(ctx)
	updates := make(chan func(), maxUpdates)
	s.updates, s.activity, s.err = updates, activity, nil
	go operation(ctx, updates)
}

func (s *setupScreen) stop() {
	if s.updates == nil {
		return
	}
	s.cancel()
	s.updates, s.activity, s.loginURL = nil, "", ""
}

func (s *setupScreen) handleKey(ctx context.Context, key keys.Event) setupResult {
	switch key.Code {
	case keys.CtrlC, keys.CtrlD, keys.EOF:
		s.stop()
		return setupCanceled
	case keys.Escape:
		return s.back()
	case keys.Failure:
		s.err = key.Err
		return setupUnfinished
	}
	if s.updates != nil {
		return setupUnfinished
	}

	switch key.Code {
	case keys.Enter:
		return s.choose(ctx)
	case keys.Up:
		s.move(-1)
	case keys.Down:
		s.move(1)
	case keys.Text, keys.Backspace, keys.Delete, keys.Left, keys.Right, keys.Home, keys.End:
		s.edit(key)
	}
	return setupUnfinished
}

func (s *setupScreen) back() setupResult {
	switch {
	case s.updates != nil:
		s.stop()
	case s.step == setupStepProvider:
		return setupCanceled
	default:
		s.step, s.err = setupStepProvider, nil
	}
	return setupUnfinished
}

func (s *setupScreen) move(direction int) {
	switch s.step {
	case setupStepProvider:
		s.providers.move(direction)
	case setupStepModel:
		s.models.move(direction)
	}
}

func (s *setupScreen) edit(key keys.Event) {
	switch s.step {
	case setupStepKey:
		if rejected := s.err != nil; rejected && key.Code == keys.Text {
			s.key.clear()
		}
		_, s.err = s.key.handleKey(key)
	case setupStepModel:
		_, s.err = s.filter.handleKey(key)
		s.filterModels()
	}
}

func (s *setupScreen) choose(ctx context.Context) setupResult {
	provider, _ := s.providers.current()
	switch s.step {
	case setupStepProvider:
		s.chooseProvider(ctx, provider)
	case setupStepKey:
		apiKey := strings.TrimSpace(s.key.text())
		if apiKey != "" || s.keySource == KeySaved {
			s.connect(ctx, provider, apiKey)
		}
	case setupStepModel:
		model, ok := s.models.current()
		if !ok {
			return setupUnfinished
		}
		if s.err = s.setup.Save(provider, model, s.runtime); s.err == nil {
			return setupSaved
		}
	}
	return setupUnfinished
}

func (s *setupScreen) chooseProvider(ctx context.Context, provider backend.Backend) {
	if provider.KeyVariable == "" {
		s.connect(ctx, provider, "")
		return
	}

	s.start(ctx, "Looking for an API key", func(operation context.Context, updates chan<- func()) {
		source, err := s.setup.FindKey(operation, provider)
		updates <- func() {
			s.stop()
			switch {
			case err != nil:
				s.err = err
			case source == KeyFromEnvironment:
				s.connect(ctx, provider, "")
			default:
				s.step, s.keySource = setupStepKey, source
				s.key.clear()
			}
		}
	})
}

func (s *setupScreen) connect(ctx context.Context, provider backend.Backend, apiKey string) {
	s.start(ctx, "Connecting to "+provider.Name, func(operation context.Context, updates chan<- func()) {
		runtime, err := s.setup.Connect(operation, provider, apiKey, func(url string) {
			updates <- func() { s.activity, s.loginURL = "Waiting for you to sign in", url }
		})
		updates <- func() {
			s.stop()
			if err != nil {
				s.err = err
				return
			}
			s.showModels(provider, runtime)
		}
	})
}

func (s *setupScreen) showModels(provider backend.Backend, runtime *backend.Runtime) {
	s.step, s.runtime = setupStepModel, runtime
	s.key.clear()
	s.filter.clear()
	s.filterModels()
	s.selectModel(s.setup.Models[provider.ID])
}

// filterModels keeps the models with every word of the filter in their name.
func (s *setupScreen) filterModels() {
	selected, _ := s.models.current()
	words := strings.Fields(strings.ToLower(s.filter.text()))
	s.models.items = slices.DeleteFunc(slices.Sorted(maps.Keys(s.runtime.Catalog)), func(model string) bool {
		name := strings.ToLower(model)
		return slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(name, word) })
	})
	s.selectModel(selected)
}

func (s *setupScreen) selectModel(model string) {
	s.models.selected = max(0, slices.Index(s.models.items, model))
}
