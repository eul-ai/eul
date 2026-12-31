package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// recorder answers requests with err and remembers them.
type recorder struct {
	requests []AccessRequest
	err      error
}

func (r *recorder) authorize(_ context.Context, request AccessRequest) error {
	r.requests = append(r.requests, request)
	return r.err
}

func TestAuthorizeAsksOnlyForMoreAccess(t *testing.T) {
	project, outside := testFolder(t), testFolder(t)
	link := filepath.Join(project, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	inside, missing := filepath.Join(project, "new"), filepath.Join(outside, "new")

	for _, test := range []struct {
		name    string
		request AccessRequest
		asked   []AccessRequest
		granted AccessRequest
	}{
		{name: "nothing", granted: AccessRequest{Write: []string{project}}},
		{name: "inside", request: AccessRequest{Write: []string{inside}}, granted: AccessRequest{Write: []string{project}}},
		{
			name:    "network",
			request: AccessRequest{Subject: "x", Network: true},
			asked:   []AccessRequest{{Subject: "x", Network: true}},
			granted: AccessRequest{Subject: "x", Network: true, Write: []string{project}},
		},
		{
			name:    "missing folder outside",
			request: AccessRequest{Write: []string{inside, missing}},
			asked:   []AccessRequest{{Write: []string{missing}}},
			granted: AccessRequest{Write: []string{project, missing}},
		},
		{
			name:    "symlink to outside",
			request: AccessRequest{Write: []string{link}},
			asked:   []AccessRequest{{Write: []string{outside}}},
			granted: AccessRequest{Write: []string{project, outside}},
		},
		{
			name:    "unsandboxed",
			request: AccessRequest{Subject: "x", Network: true, Write: []string{outside}, Unsandboxed: true},
			asked:   []AccessRequest{{Subject: "x", Unsandboxed: true}},
			granted: AccessRequest{Subject: "x", Unsandboxed: true},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			asked := &recorder{}
			policy := Policy{Writable: []string{project}, Authorizer: asked.authorize}
			granted, err := policy.Authorize(context.Background(), test.request)
			if err != nil || !reflect.DeepEqual(granted, test.granted) {
				t.Fatalf("granted = %+v, error = %v", granted, err)
			}
			if !reflect.DeepEqual(asked.requests, test.asked) {
				t.Fatalf("asked = %+v, want %+v", asked.requests, test.asked)
			}
		})
	}
	if info, err := os.Stat(missing); err != nil || !info.IsDir() {
		t.Fatalf("approved folder = %v, error = %v", info, err)
	}
}

func TestAuthorizeReturnsDenial(t *testing.T) {
	project, missing := testFolder(t), filepath.Join(testFolder(t), "new")
	denied := &recorder{err: errors.New("denied")}
	policy := Policy{Writable: []string{project}, Authorizer: denied.authorize}

	for _, request := range []AccessRequest{{Network: true}, {Write: []string{missing}}, {Unsandboxed: true}} {
		if _, err := policy.Authorize(context.Background(), request); !errors.Is(err, denied.err) {
			t.Fatalf("request %+v: error = %v", request, err)
		}
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("denied folder was created: %v", err)
	}
	if _, err := policy.Authorize(context.Background(), AccessRequest{Write: []string{"relative"}}); err == nil || len(denied.requests) != 3 {
		t.Fatalf("relative folder: error = %v, requests = %+v", err, denied.requests)
	}
}

func TestOpenFolder(t *testing.T) {
	project, outside := testFolder(t), testFolder(t)
	for link, target := range map[string]string{"inside": "folder", "outside": outside, "dangling": "missing"} {
		if err := os.Symlink(target, filepath.Join(project, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(project, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		path   string
		folder string
		name   string
		asked  bool
	}{
		{path: filepath.Join(project, "new", "file"), folder: project, name: filepath.Join("new", "file")},
		{path: filepath.Join(project, "inside", "file"), folder: project, name: filepath.Join("folder", "file")},
		{path: filepath.Join(project, "outside", "file"), folder: outside, name: "file", asked: true},
		{path: filepath.Join(outside, "new", "file"), folder: filepath.Join(outside, "new"), name: "file", asked: true},
	} {
		asked := &recorder{}
		policy := Policy{Writable: []string{project}, Authorizer: asked.authorize}
		root, name, err := policy.OpenFolder(context.Background(), test.path)
		if err != nil {
			t.Fatalf("%s: %v", test.path, err)
		}
		root.Close()
		if root.Name() != test.folder || name != test.name || len(asked.requests) > 0 != test.asked {
			t.Fatalf("%s: folder = %s, name = %s, asked = %+v", test.path, root.Name(), name, asked.requests)
		}
		if test.asked && !slices.Equal(asked.requests[0].Write, []string{test.folder}) {
			t.Fatalf("%s: asked = %+v", test.path, asked.requests)
		}
	}

	policy := Policy{Writable: []string{project}}
	if _, _, err := policy.OpenFolder(context.Background(), filepath.Join(project, "dangling", "file")); err == nil {
		t.Fatal("dangling symlink was accepted")
	}
}

func TestNewPolicyAllowsProjectTemporaryAndCacheFolders(t *testing.T) {
	home, project, temporary := testFolder(t), testFolder(t), testFolder(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("TMPDIR", temporary)

	policy, err := NewPolicy(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{project, temporary, policy.Cache} {
		if !slices.Contains(policy.Writable, folder) {
			t.Fatalf("writable = %v, want %s", policy.Writable, folder)
		}
	}
	if name, err := filepath.Rel(home, policy.Cache); err != nil || !filepath.IsLocal(name) || slices.Contains(policy.Writable, filepath.Dir(policy.Cache)) {
		t.Fatalf("cache = %s, writable = %v", policy.Cache, policy.Writable)
	}
}

func TestCovers(t *testing.T) {
	granted := AccessRequest{Network: true, Write: []string{"/a", "/b"}}
	for _, test := range []struct {
		request AccessRequest
		want    bool
	}{
		{request: AccessRequest{Network: true, Write: []string{"/b/c", "/a"}}, want: true},
		{request: AccessRequest{Write: []string{"/a", "/c"}}},
		{request: AccessRequest{Write: []string{"/ab"}}},
		{request: AccessRequest{Write: []string{"/"}}},
		{request: AccessRequest{Unsandboxed: true}},
	} {
		if got := granted.Covers(test.request); got != test.want {
			t.Fatalf("Covers(%+v) = %t", test.request, got)
		}
	}
	if (AccessRequest{Write: []string{"/"}}).Covers(AccessRequest{Network: true}) {
		t.Fatal("writing covered network access")
	}
}
