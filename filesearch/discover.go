package filesearch

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	fileDiscoveryReadBatchSize    = 256
	fileDiscoveryPublishBatchSize = 4_096
	fileDiscoveryPublishInterval  = 50 * time.Millisecond
	fileDiscoveryMaxEntries       = 250_000
	fileDiscoveryMaxDepth         = 64
	fileDiscoveryMaxTime          = 3 * time.Second
)

type fileCandidate struct {
	path      string
	name      string
	directory bool
	hidden    bool
}

type queuedDirectory struct {
	path     string
	relative string
	depth    int
	hidden   bool
}

// discovery walks a search scope breadth first and emits its entries in
// batches.
type discovery struct {
	ctx           context.Context
	spec          fileSearchSpec
	emit          func([]fileCandidate) error
	started       time.Time
	lastPublished time.Time
	queue         []queuedDirectory
	batch         []fileCandidate
	count         int
	limited       bool
	partial       bool
}

// discoverFiles reports whether it left out part of the scope.
func discoverFiles(ctx context.Context, spec fileSearchSpec, emit func([]fileCandidate) error) (bool, error) {
	if pathContainsDotGit(spec.directory) {
		return false, nil
	}

	now := time.Now()
	walk := discovery{
		ctx:           ctx,
		spec:          spec,
		emit:          emit,
		started:       now,
		lastPublished: now,
		queue:         []queuedDirectory{{path: spec.directory}},
		batch:         make([]fileCandidate, 0, fileDiscoveryPublishBatchSize),
	}
	for len(walk.queue) > 0 && !walk.limited {
		if err := walk.readNext(); err != nil {
			return false, err
		}
	}
	if err := walk.flush(); err != nil {
		return false, err
	}
	return walk.limited || walk.partial, nil
}

func (walk *discovery) readNext() error {
	if proceed, err := walk.proceed(); !proceed {
		return err
	}

	directory := walk.queue[0]
	walk.queue[0] = queuedDirectory{}
	walk.queue = walk.queue[1:]
	if err := walk.readDirectory(directory); err != nil {
		return err
	}
	if directory.depth == 0 {
		return walk.flush()
	}
	return nil
}

// proceed reports whether the walk may continue, which it may not once it is
// canceled or has reached a limit.
func (walk *discovery) proceed() (bool, error) {
	if err := walk.ctx.Err(); err != nil {
		return false, err
	}
	walk.limited = walk.count >= fileDiscoveryMaxEntries || time.Since(walk.started) >= fileDiscoveryMaxTime
	return !walk.limited, nil
}

func (walk *discovery) readDirectory(directory queuedDirectory) error {
	file, err := os.Open(directory.path)
	if err != nil {
		return walk.unreadable(directory, err)
	}
	defer file.Close()

	for {
		entries, readErr := file.ReadDir(fileDiscoveryReadBatchSize)
		for _, entry := range entries {
			if proceed, err := walk.proceed(); !proceed {
				return err
			}
			if err := walk.visit(directory, entry); err != nil {
				return err
			}
		}
		switch {
		case errors.Is(readErr, io.EOF):
			return nil
		case readErr != nil:
			return walk.unreadable(directory, readErr)
		}
	}
}

// unreadable fails the walk when its root cannot be read, and skips any other
// directory.
func (walk *discovery) unreadable(directory queuedDirectory, err error) error {
	if directory.depth == 0 {
		return err
	}
	walk.partial = true
	return nil
}

func (walk *discovery) visit(parent queuedDirectory, entry os.DirEntry) error {
	name := entry.Name()
	hidden := strings.HasPrefix(name, ".")
	switch {
	case !validDiscoveredName(name), name == ".git":
		return nil
	case hidden && walk.spec.recursive && !walk.spec.includeHidden:
		return nil
	case !entry.IsDir() && !entry.Type().IsRegular():
		return nil
	}

	candidate := fileCandidate{
		path:      filepath.Join(parent.path, name),
		name:      name,
		directory: entry.IsDir(),
		hidden:    parent.hidden || hidden,
	}
	walk.batch = append(walk.batch, candidate)
	walk.count++
	if candidate.directory && walk.spec.recursive {
		walk.enqueue(parent, candidate)
	}
	if len(walk.batch) >= fileDiscoveryPublishBatchSize || time.Since(walk.lastPublished) >= fileDiscoveryPublishInterval {
		return walk.flush()
	}
	return nil
}

func (walk *discovery) enqueue(parent queuedDirectory, candidate fileCandidate) {
	relative := filepath.Join(parent.relative, candidate.name)
	if strings.HasPrefix(candidate.name, ".") && !hiddenDirectoryRequested(relative, walk.spec.query) {
		return
	}
	if parent.depth >= fileDiscoveryMaxDepth {
		walk.partial = true
		return
	}
	walk.queue = append(walk.queue, queuedDirectory{
		path:     candidate.path,
		relative: relative,
		depth:    parent.depth + 1,
		hidden:   candidate.hidden,
	})
}

func (walk *discovery) flush() error {
	if len(walk.batch) == 0 {
		return nil
	}
	published := slices.Clone(walk.batch)
	walk.batch = walk.batch[:0]
	walk.lastPublished = time.Now()
	return walk.emit(published)
}

func hiddenDirectoryRequested(relative, query string) bool {
	relative = strings.ToLower(filepath.ToSlash(relative))
	query = strings.ToLower(filepath.ToSlash(query))
	return query == relative || strings.HasPrefix(query, relative+"/")
}

func pathContainsDotGit(path string) bool {
	path = filepath.Clean(path)
	for {
		if filepath.Base(path) == ".git" {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}

func validDiscoveredName(value string) bool {
	return value != "" && value != "." && value != ".." && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}
