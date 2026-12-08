package memlimit

import (
	"runtime/debug"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func cgroupFS(files map[string]string) fstest.MapFS {
	result := fstest.MapFS{}
	for name, content := range files {
		result[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return result
}

func TestLimitReadsCgroups(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		files map[string]string
		want int64
		found bool
	}{
		"v2 container root": {
			files: map[string]string{
				"proc/self/cgroup": "0::/\n",
				"sys/fs/cgroup/memory.max": "2147483648\n",
			},
			want: 1717986912,
			found: true,
		},
		"v2 nested group takes the tightest ancestor": {
			files: map[string]string{
				"proc/self/cgroup": "0::/ci/job\n",
				"sys/fs/cgroup/ci/job/memory.max": "max\n",
				"sys/fs/cgroup/ci/memory.max": "1000000000\n",
				"sys/fs/cgroup/memory.max": "4000000000\n",
			},
			want: 800000000,
			found: true,
		},
		"v2 group missing under the mount reads the mount": {
			files: map[string]string{
				"proc/self/cgroup": "0::/kubepods/pod1/abc\n",
				"sys/fs/cgroup/memory.max": "1000000000\n",
			},
			want: 800000000,
			found: true,
		},
		"v2 unlimited": {
			files: map[string]string{
				"proc/self/cgroup": "0::/\n",
				"sys/fs/cgroup/memory.max": "max\n",
			},
		},
		"v1 memory controller": {
			files: map[string]string{
				"proc/self/cgroup": "12:cpu,cpuacct:/docker/abc\n4:memory:/docker/abc\n",
				"sys/fs/cgroup/memory/memory.limit_in_bytes": "1000000000\n",
			},
			want: 800000000,
			found: true,
		},
		"v1 unlimited": {
			files: map[string]string{
				"proc/self/cgroup": "4:memory:/\n",
				"sys/fs/cgroup/memory/memory.limit_in_bytes": "9223372036854771712\n",
			},
		},
		"systemd hybrid reads the v1 memory controller": {
			files: map[string]string{
				"proc/self/cgroup": "4:memory:/system.slice/ci.service\n0::/system.slice/ci.service\n",
				"sys/fs/cgroup/unified/system.slice/ci.service/cgroup.procs": "1\n",
				"sys/fs/cgroup/memory/system.slice/ci.service/memory.limit_in_bytes": "500000000\n",
			},
			want: 400000000,
			found: true,
		},
		"v1 nested group takes the tightest ancestor": {
			files: map[string]string{
				"proc/self/cgroup": "4:memory:/ci/job\n",
				"sys/fs/cgroup/memory/ci/job/memory.limit_in_bytes": "9223372036854771712\n",
				"sys/fs/cgroup/memory/ci/memory.limit_in_bytes": "1000000000\n",
				"sys/fs/cgroup/memory/memory.limit_in_bytes": "9223372036854771712\n",
			},
			want: 800000000,
			found: true,
		},
		"v2 group path with a colon": {
			files: map[string]string{
				"proc/self/cgroup": "0::/ci/job:1\n",
				"sys/fs/cgroup/ci/job:1/memory.max": "1000000000\n",
			},
			want: 800000000,
			found: true,
		},
		"v2 top-level group whose name starts with two dots": {
			files: map[string]string{
				"proc/self/cgroup": "0::/..ci\n",
				"sys/fs/cgroup/..ci/memory.max": "1000000000\n",
			},
			want: 800000000,
			found: true,
		},
		"v2 group outside the namespace root has no visible limit": {
			files: map[string]string{
				"proc/self/cgroup": "0::/../outer\n",
				"sys/fs/cgroup/outer/memory.max": "1000000000\n",
				"sys/fs/cgroup/memory.max": "2000000000\n",
			},
		},
		"no memory controller": {files: map[string]string{"proc/self/cgroup": "3:cpu:/\n"}},
		"no cgroup membership": {},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				got, found, err := Limit(cgroupFS(test.files))
				if err != nil || got != test.want || found != test.found {
					t.Fatalf(
						"Limit() = %d, %t, %v, want %d, %t",
						got,
						found,
						err,
						test.want,
						test.found,
					)
				}
			},
		)
	}
}

func TestLimitRejectsMalformedCgroupFiles(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		files fs.FS
		want string
	}{
		"membership line": {
			files: cgroupFS(map[string]string{"proc/self/cgroup": "0:/\n"}),
			want: "malformed line \"0:/\" in /proc/self/cgroup",
		},
		"limit value": {
			files: cgroupFS(
				map[string]string{
					"proc/self/cgroup": "0::/\n",
					"sys/fs/cgroup/memory.max": "lots\n",
				},
			),
			want: "malformed memory limit",
		},
		"zero limit": {
			files: cgroupFS(
				map[string]string{
					"proc/self/cgroup": "0::/\n",
					"sys/fs/cgroup/memory.max": "0\n",
				},
			),
			want: "malformed memory limit",
		},
		"unreadable membership": {
			files: fstest.MapFS{"proc/self/cgroup": &fstest.MapFile{Mode: fs.ModeDir}},
			want: "read /proc/self/cgroup",
		},
		"unreadable limit": {
			files: fstest.MapFS{
				"proc/self/cgroup": &fstest.MapFile{Data: []byte("0::/\n")},
				"sys/fs/cgroup/memory.max": &fstest.MapFile{Mode: fs.ModeDir},
			},
			want: "read /sys/fs/cgroup/memory.max",
		},
		"overlong membership line": {
			files: cgroupFS(
				map[string]string{
					"proc/self/cgroup": "0::/" +
						strings.Repeat("a", 70000) +
						"\n",
				},
			),
			want: "read /proc/self/cgroup",
		},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				_, found, err := Limit(test.files)
				if err == nil ||
					found ||
					!strings.Contains(err.Error(), test.want) {
					t.Fatalf(
						"Limit() = %t, %v, want an error containing %q",
						found,
						err,
						test.want,
					)
				}
			},
		)
	}
}

func TestApplySetsLimitOnlyOnLinuxWithoutGOMEMLIMIT(t *testing.T) {
	t.Parallel()

	root := cgroupFS(
		map[string]string{
			"proc/self/cgroup": "0::/\n",
			"sys/fs/cgroup/memory.max": "1000000000\n",
		},
	)
	cases := map[string]struct {
		goos string
		configured string
		want int64
	}{
		"linux": {goos: "linux", want: 800000000},
		"explicit GOMEMLIMIT": {goos: "linux", configured: "512MiB"},
		"explicit off": {goos: "linux", configured: "off"},
		"darwin": {goos: "darwin"},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				var set int64
				got, applied, err := apply(
					test.goos,
					test.configured,
					root,
					func(limit int64) int64 {
						set = limit
						return 0
					},
				)
				if err != nil ||
					got != test.want ||
					set != test.want ||
					applied != (test.want != 0) {
					t.Fatalf(
						"apply() = %d, %t, %v and set %d, want %d",
						got,
						applied,
						err,
						set,
						test.want,
					)
				}
			},
		)
	}
}

func TestApplyReportsDetectionErrors(t *testing.T) {
	t.Parallel()

	root := cgroupFS(map[string]string{"proc/self/cgroup": "broken\n"})
	called := false
	if _, applied, err := apply(
		"linux",
		"",
		root,
		func(int64) int64 {
			called = true
			return 0
		},
	);
		err == nil || applied || called {
		t.Fatalf(
			"apply() = %t, %v, called %t, want an error and no limit",
			applied,
			err,
			called,
		)
	}
}

func TestApplyOnHostSetsAPositiveLimitOrNone(t *testing.T) {
	previous := debug.SetMemoryLimit(-1)
	t.Cleanup(
		func() {
			debug.SetMemoryLimit(previous)
		},
	)
	// Apply reads the real host. Without a memory-limited cgroup it sets
	// nothing; inside one it sets a positive limit.
	limit, applied, err := Apply()
	if err != nil || (applied && limit <= 0) {
		t.Fatalf("Apply() = %d, %t, %v", limit, applied, err)
	}
}
