//  Copyright 2017 Google Inc. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.

package report

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/google/pprof/internal/binutils"
	"github.com/google/pprof/profile"
)

func TestWebList(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("weblist only tested on x86-64 linux")
	}

	cpu := readProfile(filepath.Join("testdata", "sample.cpu"), t)
	rpt := New(cpu, &Options{
		OutputFormat: WebList,
		Symbol:       regexp.MustCompile("busyLoop"),
		SampleValue:  func(v []int64) int64 { return v[1] },
		SampleUnit:   cpu.SampleType[1].Unit,
	})
	result, err := MakeWebList(rpt, &binutils.Binutils{}, -1)
	if err != nil {
		t.Fatalf("could not generate weblist: %v", err)
	}
	output := fmt.Sprint(result)

	for _, expect := range []string{"func busyLoop", "call.*mapassign"} {
		if match, _ := regexp.MatchString(expect, output); !match {
			t.Errorf("weblist output does not contain '%s':\n%s", expect, output)
		}
	}
}

func TestSourceSyntheticAddress(t *testing.T) {
	testSourceMapping(t, true)
}

func TestSourceMissingMapping(t *testing.T) {
	testSourceMapping(t, false)
}

// testSourceMapping checks that source info is found even when no applicable
// Mapping/objectFile exists. The locations used in the test are either zero
// (if zeroAddress is true), or non-zero (otherwise).
func testSourceMapping(t *testing.T, zeroAddress bool) {
	nextAddr := uint64(0)

	makeLoc := func(name, fname string, line int64) *profile.Location {
		if !zeroAddress {
			nextAddr++
		}
		return &profile.Location{
			Address: nextAddr,
			Line: []profile.Line{
				{
					Function: &profile.Function{Name: name, Filename: fname},
					Line:     line,
				},
			},
		}
	}

	// Create profile that will need synthetic addresses since it has no mappings.
	foo100 := makeLoc("foo", "foo.go", 100)
	bar50 := makeLoc("bar", "bar.go", 50)
	prof := &profile.Profile{
		Sample: []*profile.Sample{
			{
				Value:    []int64{9},
				Location: []*profile.Location{foo100, bar50},
			},
			{
				Value:    []int64{17},
				Location: []*profile.Location{bar50},
			},
		},
	}
	rpt := &Report{
		prof: prof,
		options: &Options{
			Symbol:      regexp.MustCompile("foo|bar"),
			SampleValue: func(s []int64) int64 { return s[0] },
		},
		formatValue: func(v int64) string { return fmt.Sprint(v) },
	}

	result, err := MakeWebList(rpt, nil, -1)
	if err != nil {
		t.Fatalf("MakeWebList returned unexpected error: %v", err)
	}
	got := fmt.Sprint(result)

	expect := regexp.MustCompile(
		`(?s)` + // Allow "." to match newline
			`bar\.go.* 50\b.* 17 +26 .*` +
			`foo\.go.* 100\b.* 9 +9 `)
	if !expect.MatchString(got) {
		t.Errorf("expected regular expression %v does not match  output:\n%s\n", expect, got)
	}
}

func TestOpenSourceFile(t *testing.T) {
	tempdir, err := os.MkdirTemp("", "")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	const lsep = string(filepath.ListSeparator)
	for _, tc := range []struct {
		desc       string
		searchPath string
		trimPath   string
		fs         []string
		path       string
		wantPath   string // If empty, error is wanted.
	}{
		{
			desc:     "exact absolute path is found",
			fs:       []string{"foo/bar.cc"},
			path:     "$dir/foo/bar.cc",
			wantPath: "$dir/foo/bar.cc",
		},
		{
			desc:       "exact relative path is found",
			searchPath: "$dir",
			fs:         []string{"foo/bar.cc"},
			path:       "foo/bar.cc",
			wantPath:   "$dir/foo/bar.cc",
		},
		{
			desc:       "multiple search path",
			searchPath: "some/path" + lsep + "$dir",
			fs:         []string{"foo/bar.cc"},
			path:       "foo/bar.cc",
			wantPath:   "$dir/foo/bar.cc",
		},
		{
			desc:       "relative path is found in parent dir",
			searchPath: "$dir/foo/bar",
			fs:         []string{"bar.cc", "foo/bar/baz.cc"},
			path:       "bar.cc",
			wantPath:   "$dir/bar.cc",
		},
		{
			desc:       "trims configured prefix",
			searchPath: "$dir",
			trimPath:   "some-path" + lsep + "/some/remote/path",
			fs:         []string{"my-project/foo/bar.cc"},
			path:       "/some/remote/path/my-project/foo/bar.cc",
			wantPath:   "$dir/my-project/foo/bar.cc",
		},
		{
			desc:       "trims heuristically",
			searchPath: "$dir/my-project",
			fs:         []string{"my-project/foo/bar.cc"},
			path:       "/some/remote/path/my-project/foo/bar.cc",
			wantPath:   "$dir/my-project/foo/bar.cc",
		},
		{
			desc: "error when not found",
			path: "foo.cc",
		},
		{
			desc:       "directory is not matched",
			searchPath: "$dir",
			fs:         []string{"foo/bar.cc"},
			path:       "foo",
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			defer func() {
				if err := os.RemoveAll(tempdir); err != nil {
					t.Fatalf("failed to remove dir %q: %v", tempdir, err)
				}
			}()
			for _, f := range tc.fs {
				path := filepath.Join(tempdir, filepath.FromSlash(f))
				dir := filepath.Dir(path)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatalf("failed to create dir %q: %v", dir, err)
				}
				if err := os.WriteFile(path, nil, 0644); err != nil {
					t.Fatalf("failed to create file %q: %v", path, err)
				}
			}
			tc.searchPath = filepath.FromSlash(strings.ReplaceAll(tc.searchPath, "$dir", tempdir))
			tc.path = filepath.FromSlash(strings.Replace(tc.path, "$dir", tempdir, 1))
			tc.wantPath = filepath.FromSlash(strings.Replace(tc.wantPath, "$dir", tempdir, 1))
			sourceDirs := filepath.SplitList(tc.searchPath)
			trimDirs := filepath.SplitList(tc.trimPath)
			if file, err := openSourceFile(tc.path, sourceDirs, trimDirs); err != nil && tc.wantPath != "" {
				t.Errorf("openSourceFile(%q, %q, %q) = err %v, want path %q", tc.path, tc.searchPath, tc.trimPath, err, tc.wantPath)
			} else if err == nil {
				defer file.Close()
				gotPath := file.Name()
				if tc.wantPath == "" {
					t.Errorf("openSourceFile(%q, %q, %q) = %q, want error", tc.path, tc.searchPath, tc.trimPath, gotPath)
				} else if gotPath != tc.wantPath {
					t.Errorf("openSourceFile(%q, %q, %q) = %q, want path %q", tc.path, tc.searchPath, tc.trimPath, gotPath, tc.wantPath)
				}
			}
		})
	}
}

func TestOpenGorootSourceFile(t *testing.T) {
	gorootSrc := filepath.Join(t.TempDir(), "goroot", "src")
	for _, f := range []string{"runtime/proc.go", "fmt/print.go"} {
		path := filepath.Join(gorootSrc, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatalf("failed to create dir for %q: %v", path, err)
		}
		if err := os.WriteFile(path, nil, 0644); err != nil {
			t.Fatalf("failed to create file %q: %v", path, err)
		}
	}
	for _, tc := range []struct {
		desc     string
		path     string
		noGoroot bool
		wantPath string // Relative to gorootSrc. If empty, error is wanted.
	}{
		{
			desc:     "absolute path under a foreign GOROOT",
			path:     "/usr/local/go/src/runtime/proc.go",
			wantPath: "runtime/proc.go",
		},
		{
			desc:     "absolute path with multiple src components",
			path:     "/home/user/src/go/src/fmt/print.go",
			wantPath: "fmt/print.go",
		},
		{
			desc:     "relative path from a -trimpath build",
			path:     "runtime/proc.go",
			wantPath: "runtime/proc.go",
		},
		{
			desc: "absolute path without a src component",
			path: "/usr/local/go/runtime/proc.go",
		},
		{
			desc: "file missing from GOROOT",
			path: "/usr/local/go/src/runtime/missing.go",
		},
		{
			desc:     "unknown GOROOT",
			path:     "/usr/local/go/src/runtime/proc.go",
			noGoroot: true,
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			src := gorootSrc
			if tc.noGoroot {
				src = ""
			}
			path := filepath.FromSlash(tc.path)
			f, err := openGorootSourceFile(path, src)
			if tc.wantPath == "" {
				if err == nil {
					gotPath := f.Name()
					f.Close()
					t.Fatalf("openGorootSourceFile(%q) = %q, want error", path, gotPath)
				}
				return
			}
			if err != nil {
				t.Fatalf("openGorootSourceFile(%q) = err %v, want path %q", path, err, tc.wantPath)
			}
			defer f.Close()
			if want := filepath.Join(src, filepath.FromSlash(tc.wantPath)); f.Name() != want {
				t.Errorf("openGorootSourceFile(%q) = %q, want %q", path, f.Name(), want)
			}
		})
	}
}

func TestOpenSourceFileGorootFallback(t *testing.T) {
	fakeGorootSrc := filepath.Join(t.TempDir(), "goroot", "src")
	path := filepath.Join(fakeGorootSrc, "runtime", "proc.go")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("failed to create dir for %q: %v", path, err)
	}
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatalf("failed to create file %q: %v", path, err)
	}
	savedGorootSrc := gorootSrc
	gorootSrc = fakeGorootSrc
	defer func() { gorootSrc = savedGorootSrc }()

	for _, tc := range []struct {
		desc string
		path string
	}{
		{
			desc: "absolute path under a foreign GOROOT",
			path: "/usr/local/go/src/runtime/proc.go",
		},
		{
			desc: "relative path from a -trimpath build",
			path: "runtime/proc.go",
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			f, err := openSourceFile(filepath.FromSlash(tc.path), nil, nil)
			if err != nil {
				t.Fatalf("openSourceFile(%q) = err %v, want path %q", tc.path, err, path)
			}
			defer f.Close()
			if f.Name() != path {
				t.Errorf("openSourceFile(%q) = %q, want %q", tc.path, f.Name(), path)
			}
		})
	}
}

func TestOpenGomodcacheSourceFile(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "go", "pkg", "mod")
	for _, f := range []string{
		"github.com/!foo!bar/baz@v1.2.3/qux.go",
		"github.com/!foo!bar/baz@v1.2.3/internal/Quux.go",
		"example.org/mod@v0.1.0/a/b.go",
	} {
		path := filepath.Join(cacheDir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatalf("failed to create dir for %q: %v", path, err)
		}
		if err := os.WriteFile(path, nil, 0644); err != nil {
			t.Fatalf("failed to create file %q: %v", path, err)
		}
	}
	for _, tc := range []struct {
		desc     string
		path     string
		noCache  bool
		wantPath string // Relative to cacheDir. If empty, error is wanted.
	}{
		{
			desc:     "relative path from a -trimpath build with uppercase module name",
			path:     "github.com/FooBar/baz@v1.2.3/qux.go",
			wantPath: "github.com/!foo!bar/baz@v1.2.3/qux.go",
		},
		{
			desc:     "relative path from a -trimpath build with lowercase module name",
			path:     "example.org/mod@v0.1.0/a/b.go",
			wantPath: "example.org/mod@v0.1.0/a/b.go",
		},
		{
			desc:     "uppercase in the file part is not escaped",
			path:     "github.com/FooBar/baz@v1.2.3/internal/Quux.go",
			wantPath: "github.com/!foo!bar/baz@v1.2.3/internal/Quux.go",
		},
		{
			desc:     "absolute path under a foreign module cache",
			path:     "/home/user/go/pkg/mod/github.com/!foo!bar/baz@v1.2.3/qux.go",
			wantPath: "github.com/!foo!bar/baz@v1.2.3/qux.go",
		},
		{
			desc:     "absolute path with multiple pkg/mod components",
			path:     "/srv/pkg/mod/build/go/pkg/mod/example.org/mod@v0.1.0/a/b.go",
			wantPath: "example.org/mod@v0.1.0/a/b.go",
		},
		{
			desc: "relative path without a module version",
			path: "github.com/FooBar/baz/qux.go",
		},
		{
			desc: "absolute path without a pkg/mod component",
			path: "/home/user/go/github.com/!foo!bar/baz@v1.2.3/qux.go",
		},
		{
			desc: "module missing from the cache",
			path: "github.com/FooBar/missing@v1.2.3/qux.go",
		},
		{
			desc:    "unknown module cache location",
			path:    "github.com/FooBar/baz@v1.2.3/qux.go",
			noCache: true,
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			cache := cacheDir
			if tc.noCache {
				cache = ""
			}
			path := filepath.FromSlash(tc.path)
			f, err := openGomodcacheSourceFile(path, cache)
			if tc.wantPath == "" {
				if err == nil {
					gotPath := f.Name()
					f.Close()
					t.Fatalf("openGomodcacheSourceFile(%q) = %q, want error", path, gotPath)
				}
				return
			}
			if err != nil {
				t.Fatalf("openGomodcacheSourceFile(%q) = err %v, want path %q", path, err, tc.wantPath)
			}
			defer f.Close()
			if want := filepath.Join(cache, filepath.FromSlash(tc.wantPath)); f.Name() != want {
				t.Errorf("openGomodcacheSourceFile(%q) = %q, want %q", path, f.Name(), want)
			}
		})
	}
}

func TestSplitModuleVersion(t *testing.T) {
	for _, tc := range []struct {
		path   string
		modVer string
		file   string
		ok     bool
	}{
		{path: "github.com/foo/bar@v1.2.3/qux.go", modVer: "github.com/foo/bar@v1.2.3", file: "qux.go", ok: true},
		{path: "github.com/foo/bar@v1.2.3", modVer: "github.com/foo/bar@v1.2.3", ok: true},
		{path: "github.com/foo/bar/qux.go", ok: false},
	} {
		modVer, file, ok := splitModuleVersion(tc.path)
		if modVer != tc.modVer || file != tc.file || ok != tc.ok {
			t.Errorf("splitModuleVersion(%q) = %q, %q, %v, want %q, %q, %v", tc.path, modVer, file, ok, tc.modVer, tc.file, tc.ok)
		}
	}
}

func TestEscapeModulePath(t *testing.T) {
	for _, tc := range []struct {
		path string
		want string
		ok   bool
	}{
		{path: "example.org/mod@v0.1.0/a/b.go", want: "example.org/mod@v0.1.0/a/b.go", ok: true},
		{path: "github.com/FooBar/Baz@v1.2.3/qux.go", want: "github.com/!foo!bar/!baz@v1.2.3/qux.go", ok: true},
		{path: "example.org/mod@v1.0.0-RC1/x/Y.go", want: "example.org/mod@v1.0.0-!r!c1/x/Y.go", ok: true},
		{path: "github.com/FooBar/baz@v1.2.3", want: "github.com/!foo!bar/baz@v1.2.3", ok: true},
		{path: "github.com/FooBar/baz/qux.go", ok: false},
	} {
		got, ok := escapeModulePath(tc.path)
		if ok != tc.ok || got != tc.want {
			t.Errorf("escapeModulePath(%q) = %q, %v, want %q, %v", tc.path, got, ok, tc.want, tc.ok)
		}
	}
}

func TestOpenSourceFileGomodcacheFallback(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "go", "pkg", "mod")
	path := filepath.Join(cacheDir, filepath.FromSlash("github.com/!foo!bar/baz@v1.2.3/qux.go"))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("failed to create dir for %q: %v", path, err)
	}
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatalf("failed to create file %q: %v", path, err)
	}
	savedGomodCache := gomodCache
	gomodCache = cacheDir
	defer func() { gomodCache = savedGomodCache }()

	for _, tc := range []struct {
		desc string
		path string
	}{
		{
			desc: "relative path from a -trimpath build",
			path: "github.com/FooBar/baz@v1.2.3/qux.go",
		},
		{
			desc: "absolute path under a foreign module cache",
			path: "/home/user/go/pkg/mod/github.com/!foo!bar/baz@v1.2.3/qux.go",
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			f, err := openSourceFile(filepath.FromSlash(tc.path), nil, nil)
			if err != nil {
				t.Fatalf("openSourceFile(%q) = err %v, want path %q", tc.path, err, path)
			}
			defer f.Close()
			if f.Name() != path {
				t.Errorf("openSourceFile(%q) = %q, want %q", tc.path, f.Name(), path)
			}
		})
	}
}

func TestOpenVendoredSourceFile(t *testing.T) {
	tempdir := t.TempDir()
	for _, f := range []string{
		"vendor/github.com/foo/bar/qux.go",
		"vendor/github.com/FooBar/baz/quux.go",
		"sub/dir/placeholder.go",
	} {
		path := filepath.Join(tempdir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatalf("failed to create dir for %q: %v", path, err)
		}
		if err := os.WriteFile(path, nil, 0644); err != nil {
			t.Fatalf("failed to create file %q: %v", path, err)
		}
	}
	for _, tc := range []struct {
		desc       string
		searchPath string // Elements relative to tempdir; "." is tempdir itself.
		path       string
		wantPath   string // Relative to tempdir. If empty, error is wanted.
	}{
		{
			desc:       "module path with version",
			searchPath: ".",
			path:       "github.com/foo/bar@v1.2.3/qux.go",
			wantPath:   "vendor/github.com/foo/bar/qux.go",
		},
		{
			desc:       "module path without version",
			searchPath: ".",
			path:       "github.com/foo/bar/qux.go",
			wantPath:   "vendor/github.com/foo/bar/qux.go",
		},
		{
			desc:       "module path with uppercase letters is not escaped",
			searchPath: ".",
			path:       "github.com/FooBar/baz@v1.2.3/quux.go",
			wantPath:   "vendor/github.com/FooBar/baz/quux.go",
		},
		{
			desc:       "vendor directory in a parent of the search path",
			searchPath: "sub/dir",
			path:       "github.com/foo/bar@v1.2.3/qux.go",
			wantPath:   "vendor/github.com/foo/bar/qux.go",
		},
		{
			desc:       "multiple search path",
			searchPath: "sub/dir/does-not-exist:.",
			path:       "github.com/foo/bar@v1.2.3/qux.go",
			wantPath:   "vendor/github.com/foo/bar/qux.go",
		},
		{
			desc:       "file missing from the vendor directory",
			searchPath: ".",
			path:       "github.com/foo/bar@v1.2.3/missing.go",
		},
		{
			desc:       "absolute path",
			searchPath: ".",
			path:       "$abs/github.com/foo/bar@v1.2.3/qux.go",
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			var sourceDirs []string
			for _, d := range strings.Split(tc.searchPath, ":") {
				sourceDirs = append(sourceDirs, filepath.Join(tempdir, filepath.FromSlash(d)))
			}
			path := filepath.FromSlash(tc.path)
			if strings.HasPrefix(tc.path, "$abs/") {
				path = filepath.Join(tempdir, filepath.FromSlash(strings.TrimPrefix(tc.path, "$abs/")))
			}
			f, err := openVendoredSourceFile(path, sourceDirs)
			if tc.wantPath == "" {
				if err == nil {
					gotPath := f.Name()
					f.Close()
					t.Fatalf("openVendoredSourceFile(%q, %q) = %q, want error", path, sourceDirs, gotPath)
				}
				return
			}
			if err != nil {
				t.Fatalf("openVendoredSourceFile(%q, %q) = err %v, want path %q", path, sourceDirs, err, tc.wantPath)
			}
			defer f.Close()
			if want := filepath.Join(tempdir, filepath.FromSlash(tc.wantPath)); f.Name() != want {
				t.Errorf("openVendoredSourceFile(%q, %q) = %q, want %q", path, sourceDirs, f.Name(), want)
			}
		})
	}
}

func TestStripModuleVersion(t *testing.T) {
	for _, tc := range []struct {
		path string
		want string
	}{
		{path: "github.com/foo/bar@v1.2.3/qux.go", want: "github.com/foo/bar/qux.go"},
		{path: "github.com/foo/bar/qux.go", want: "github.com/foo/bar/qux.go"},
		{path: "github.com/foo/bar@v1.2.3", want: "github.com/foo/bar"},
		{path: "gopkg.in/yaml.v2@v2.4.0/yaml.go", want: "gopkg.in/yaml.v2/yaml.go"},
	} {
		if got := stripModuleVersion(tc.path); got != tc.want {
			t.Errorf("stripModuleVersion(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestOpenSourceFileVendorFallback(t *testing.T) {
	tempdir := t.TempDir()
	path := filepath.Join(tempdir, filepath.FromSlash("vendor/github.com/foo/bar/qux.go"))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("failed to create dir for %q: %v", path, err)
	}
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatalf("failed to create file %q: %v", path, err)
	}

	f, err := openSourceFile(filepath.FromSlash("github.com/foo/bar@v1.2.3/qux.go"), []string{tempdir}, nil)
	if err != nil {
		t.Fatalf("openSourceFile = err %v, want path %q", err, path)
	}
	defer f.Close()
	if f.Name() != path {
		t.Errorf("openSourceFile = %q, want %q", f.Name(), path)
	}
}

func TestOpenSourceFileBySuffix(t *testing.T) {
	tempdir := t.TempDir()
	for _, f := range []string{
		"main.go",
		"app/vmselect/main.go",
		"other/x/foo/bar.go",
		"foo/bar.go",
	} {
		path := filepath.Join(tempdir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatalf("failed to create dir for %q: %v", path, err)
		}
		if err := os.WriteFile(path, nil, 0644); err != nil {
			t.Fatalf("failed to create file %q: %v", path, err)
		}
	}
	for _, tc := range []struct {
		desc       string
		searchPath string // Elements relative to tempdir; "." is tempdir itself.
		path       string
		wantPath   string // Relative to tempdir. If empty, error is wanted.
	}{
		{
			desc:       "relative main module path from a -trimpath build",
			searchPath: ".",
			path:       "github.com/foo/bar/app/vmselect/main.go",
			wantPath:   "app/vmselect/main.go",
		},
		{
			desc:       "file in the module root",
			searchPath: ".",
			path:       "github.com/foo/bar/main.go",
			wantPath:   "main.go",
		},
		{
			desc:       "absolute path from a foreign build directory",
			searchPath: ".",
			path:       "/remote/build/dir/app/vmselect/main.go",
			wantPath:   "app/vmselect/main.go",
		},
		{
			desc:       "longest suffix wins over search directory order",
			searchPath: ".:other",
			path:       "github.com/a/x/foo/bar.go",
			wantPath:   "other/x/foo/bar.go",
		},
		{
			desc:       "not found",
			searchPath: ".",
			path:       "github.com/foo/bar/app/vmselect/missing.go",
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			var sourceDirs []string
			for _, d := range strings.Split(tc.searchPath, ":") {
				sourceDirs = append(sourceDirs, filepath.Join(tempdir, filepath.FromSlash(d)))
			}
			path := filepath.FromSlash(tc.path)
			f, err := openSourceFileBySuffix(path, sourceDirs)
			if tc.wantPath == "" {
				if err == nil {
					gotPath := f.Name()
					f.Close()
					t.Fatalf("openSourceFileBySuffix(%q, %q) = %q, want error", path, sourceDirs, gotPath)
				}
				return
			}
			if err != nil {
				t.Fatalf("openSourceFileBySuffix(%q, %q) = err %v, want path %q", path, sourceDirs, err, tc.wantPath)
			}
			defer f.Close()
			if want := filepath.Join(tempdir, filepath.FromSlash(tc.wantPath)); f.Name() != want {
				t.Errorf("openSourceFileBySuffix(%q, %q) = %q, want %q", path, sourceDirs, f.Name(), want)
			}
		})
	}
}

func TestOpenSourceFileSuffixFallback(t *testing.T) {
	tempdir := t.TempDir()
	path := filepath.Join(tempdir, filepath.FromSlash("app/vmselect/main.go"))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("failed to create dir for %q: %v", path, err)
	}
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatalf("failed to create file %q: %v", path, err)
	}

	for _, tc := range []struct {
		desc string
		path string
	}{
		{
			desc: "relative main module path from a -trimpath build",
			path: "github.com/foo/bar/app/vmselect/main.go",
		},
		{
			desc: "absolute path from a foreign build directory",
			path: "/remote/build/dir/app/vmselect/main.go",
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			f, err := openSourceFile(filepath.FromSlash(tc.path), []string{tempdir}, nil)
			if err != nil {
				t.Fatalf("openSourceFile(%q) = err %v, want path %q", tc.path, err, path)
			}
			defer f.Close()
			if f.Name() != path {
				t.Errorf("openSourceFile(%q) = %q, want %q", tc.path, f.Name(), path)
			}
		})
	}
}

func TestIndentation(t *testing.T) {
	for _, c := range []struct {
		str        string
		wantIndent int
	}{
		{"", 0},
		{"foobar", 0},
		{"  foo", 2},
		{"\tfoo", 8},
		{"\t foo", 9},
		{"  \tfoo", 8},
		{"       \tfoo", 8},
		{"        \tfoo", 16},
	} {
		if n := indentation(c.str); n != c.wantIndent {
			t.Errorf("indentation(%v): got %d, want %d", c.str, n, c.wantIndent)
		}
	}
}

func TestRightPad(t *testing.T) {
	for _, c := range []struct {
		pad    int
		in     string
		expect string
	}{
		{0, "", ""},
		{4, "", "    "},
		{4, "x", "x   "},
		{4, "abcd", "abcd"},   // No padding because of overflow
		{4, "abcde", "abcde"}, // No padding because of overflow
		{10, "\tx", "        x "},
		{10, "w\txy\tz", "w       xy      z"},
		{20, "w\txy\tz", "w       xy      z   "},
	} {
		out := rightPad(c.in, c.pad)
		if out != c.expect {
			t.Errorf("rightPad(%q, %d): got %q, want %q", c.in, c.pad, out, c.expect)
		}
	}
}

func readProfile(fname string, t *testing.T) *profile.Profile {
	file, err := os.Open(fname)
	if err != nil {
		t.Fatalf("%s: could not open profile: %v", fname, err)
	}
	defer file.Close()
	p, err := profile.Parse(file)
	if err != nil {
		t.Fatalf("%s: could not parse profile: %v", fname, err)
	}

	// Fix file names so they do not include absolute path names.
	fix := func(s string) string {
		const testdir = "/internal/report/"
		pos := strings.Index(s, testdir)
		if pos == -1 {
			return s
		}
		return s[pos+len(testdir):]
	}
	for _, m := range p.Mapping {
		m.File = fix(m.File)
	}
	for _, f := range p.Function {
		f.Filename = fix(f.Filename)
	}

	return p
}
