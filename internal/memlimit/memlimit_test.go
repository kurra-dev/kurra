package memlimit

import (
	"testing"
	"testing/fstest"
)

func file(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

const gib = 1 << 30

func TestCgroupLimit(t *testing.T) {
	cases := []struct {
		name   string
		fsys   fstest.MapFS
		want   int64
		wantOK bool
	}{
		{"no cgroup files", fstest.MapFS{}, 0, false},
		{"v2 in a cgroup namespace", fstest.MapFS{
			"proc/self/cgroup":         file("0::/\n"),
			"sys/fs/cgroup/memory.max": file("1073741824\n"),
		}, gib, true},
		{"v2 unlimited", fstest.MapFS{
			"proc/self/cgroup":         file("0::/\n"),
			"sys/fs/cgroup/memory.max": file("max\n"),
		}, 0, false},
		{"v2 without /proc/self/cgroup reads the mount", fstest.MapFS{
			"sys/fs/cgroup/memory.max": file("536870912"),
		}, gib / 2, true},
		{"v2 host view: the lowest of the cgroup and its ancestors", fstest.MapFS{
			"proc/self/cgroup":                           file("0::/kubepods/pod1/ctr\n"),
			"sys/fs/cgroup/kubepods/pod1/ctr/memory.max": file("max"),
			"sys/fs/cgroup/kubepods/pod1/memory.max":     file("2147483648"),
			"sys/fs/cgroup/kubepods/memory.max":          file("8589934592"),
		}, 2 * gib, true},
		{"v2 garbage is no limit", fstest.MapFS{
			"sys/fs/cgroup/memory.max": file("lots"),
		}, 0, false},
		{"v1 container with its own cgroup at the mount", fstest.MapFS{
			"proc/self/cgroup":                           file("12:pids:/docker/abc\n4:memory:/docker/abc\n1:name=systemd:/docker/abc\n"),
			"sys/fs/cgroup/memory/memory.limit_in_bytes": file("1073741824\n"),
		}, gib, true},
		{"v1 unlimited is a page-aligned value near 2^63", fstest.MapFS{
			"proc/self/cgroup":                           file("4:memory:/\n"),
			"sys/fs/cgroup/memory/memory.limit_in_bytes": file("9223372036854771712\n"),
		}, 0, false},
		{"v1 memory listed with another controller", fstest.MapFS{
			"proc/self/cgroup": file("5:cpuacct,memory:/a\n"),
			"sys/fs/cgroup/memory/a/memory.limit_in_bytes": file("3221225472"),
		}, 3 * gib, true},
		{"hybrid: v2 has no memory controller, v1 has the limit", fstest.MapFS{
			"proc/self/cgroup": file("0::/a\n4:memory:/a\n"),
			"sys/fs/cgroup/memory/a/memory.limit_in_bytes": file("1073741824"),
		}, gib, true},
		{"zero is no limit", fstest.MapFS{
			"sys/fs/cgroup/memory.max": file("0"),
		}, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := CgroupLimit(tc.fsys)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("CgroupLimit = %d, %v; want %d, %v", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// recorder stands in for debug.SetMemoryLimit.
type recorder struct {
	current int64
	sets    []int64
}

func (r *recorder) set(v int64) int64 {
	prev := r.current
	if v >= 0 {
		r.current = v
		r.sets = append(r.sets, v)
	}
	return prev
}

func env(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }

func TestApply(t *testing.T) {
	limited := fstest.MapFS{"sys/fs/cgroup/memory.max": file("1000000000")}

	t.Run("sets the ratio of the container limit", func(t *testing.T) {
		r := &recorder{current: 1<<63 - 1}
		d := apply(limited, env(nil), 0.85, r.set)
		if d.Limit != 850000000 || d.Cgroup != 1000000000 || d.Reason != "" {
			t.Fatalf("Decision = %+v", d)
		}
		if len(r.sets) != 1 || r.sets[0] != 850000000 {
			t.Fatalf("set calls = %v, want [850000000]", r.sets)
		}
	})
	t.Run("an explicit GOMEMLIMIT wins", func(t *testing.T) {
		r := &recorder{current: 123 << 20}
		d := apply(limited, env(map[string]string{"GOMEMLIMIT": "123MiB"}), 0.85, r.set)
		if len(r.sets) != 0 {
			t.Fatalf("set the limit to %v over GOMEMLIMIT", r.sets)
		}
		if d.Limit != 123<<20 || d.Reason == "" {
			t.Fatalf("Decision = %+v, want the runtime's limit and a reason", d)
		}
	})
	t.Run("ratio 0 disables", func(t *testing.T) {
		r := &recorder{}
		if d := apply(limited, env(nil), 0, r.set); len(r.sets) != 0 || d.Limit != 0 || d.Reason == "" {
			t.Fatalf("Decision = %+v, sets = %v", d, r.sets)
		}
	})
	t.Run("no container limit sets nothing", func(t *testing.T) {
		r := &recorder{}
		if d := apply(fstest.MapFS{}, env(nil), 0.85, r.set); len(r.sets) != 0 || d.Limit != 0 || d.Reason == "" {
			t.Fatalf("Decision = %+v, sets = %v", d, r.sets)
		}
	})
	t.Run("a ratio over 1 is capped at the container limit", func(t *testing.T) {
		r := &recorder{}
		if d := apply(limited, env(nil), 1.5, r.set); d.Limit != 1000000000 {
			t.Fatalf("Decision = %+v", d)
		}
	})
}
