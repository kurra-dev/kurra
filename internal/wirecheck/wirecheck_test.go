package wirecheck

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

type iface interface{ M() }

type ptrImpl struct{}

func (*ptrImpl) M() {}

// valImpl is implemented by a struct value, the shape of a stateless default
// stored in an interface field.
type valImpl struct{}

func (valImpl) M() {}

type mapImpl map[string]int

func (mapImpl) M() {}

type funcImpl func()

func (funcImpl) M() {}

type sliceImpl []int

func (sliceImpl) M() {}

type deps struct {
	P  *ptrImpl       `wire:"required"`
	M  map[string]int `wire:"required"`
	S  []int          `wire:"required"`
	F  func()         `wire:"required"`
	C  chan int       `wire:"required"`
	I  iface          `wire:"required"`
	OP *ptrImpl       `wire:"optional"`
	OI iface          `wire:"optional"`
	N  int            `wire:"optional"`
	D  time.Duration  `wire:"optional"`
	U  *ptrImpl
	X  func(string) int `wire:"optional"`
}

func full() deps {
	return deps{
		P: &ptrImpl{},
		M: map[string]int{},
		S: []int{},
		F: func() {},
		C: make(chan int),
		I: valImpl{},
	}
}

func TestMissing(t *testing.T) {
	tests := []struct {
		name string
		mut  func(*deps)
		want []string
	}{
		{"all set", func(*deps) {}, nil},
		{"nil pointer", func(d *deps) { d.P = nil }, []string{"P"}},
		{"nil map", func(d *deps) { d.M = nil }, []string{"M"}},
		{"empty non-nil map is set", func(d *deps) { d.M = map[string]int{} }, nil},
		{"nil slice", func(d *deps) { d.S = nil }, []string{"S"}},
		{"empty non-nil slice is set", func(d *deps) { d.S = []int{} }, nil},
		{"nil func", func(d *deps) { d.F = nil }, []string{"F"}},
		{"nil chan", func(d *deps) { d.C = nil }, []string{"C"}},
		{"nil interface", func(d *deps) { d.I = nil }, []string{"I"}},
		{"typed nil pointer in interface", func(d *deps) { d.I = (*ptrImpl)(nil) }, []string{"I"}},
		{"non-nil pointer in interface", func(d *deps) { d.I = &ptrImpl{} }, nil},
		{"struct value in interface is set", func(d *deps) { d.I = valImpl{} }, nil},
		{"nil map in interface", func(d *deps) { d.I = mapImpl(nil) }, []string{"I"}},
		{"non-nil map in interface", func(d *deps) { d.I = mapImpl{} }, nil},
		{"nil func in interface", func(d *deps) { d.I = funcImpl(nil) }, []string{"I"}},
		{"non-nil func in interface", func(d *deps) { d.I = funcImpl(func() {}) }, nil},
		{"nil slice in interface", func(d *deps) { d.I = sliceImpl(nil) }, []string{"I"}},
		{"optional and untagged fields are ignored", func(d *deps) { d.OP, d.OI, d.U, d.X = nil, nil, nil, nil }, nil},
		{"declaration order", func(d *deps) { d.I, d.P, d.F = nil, nil, nil }, []string{"P", "F", "I"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := full()
			tc.mut(&d)
			if got := Missing(d); !slices.Equal(got, tc.want) {
				t.Errorf("Missing(value) = %v, want %v", got, tc.want)
			}
			if got := Missing(&d); !slices.Equal(got, tc.want) {
				t.Errorf("Missing(pointer) = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMissing_ZeroStructReportsEveryRequiredField(t *testing.T) {
	want := []string{"P", "M", "S", "F", "C", "I"}
	if got := Missing(deps{}); !slices.Equal(got, want) {
		t.Errorf("Missing(deps{}) = %v, want %v", got, want)
	}
}

// A struct held by an interface has no nil to find: calling IsNil on it would
// panic, so it must count as set.
func TestMissing_StructValueInInterfaceDoesNotPanic(t *testing.T) {
	d := full()
	d.I = valImpl{}
	if got := Missing(d); got != nil {
		t.Errorf("Missing = %v, want none", got)
	}
}

func TestMissing_ArgumentsThatAreNotAStruct(t *testing.T) {
	var nilDeps *deps
	for name, arg := range map[string]any{
		"nil":                nil,
		"nil struct pointer": nilDeps,
		"int":                1,
		"string":             "x",
		"slice":              []deps{{}},
		"map":                map[string]deps{},
		"pointer to pointer": new(*deps),
		"func":               func() {},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Missing(arg); got != nil {
				t.Errorf("Missing = %v, want nil", got)
			}
			if got := Unclassified(arg); got != nil {
				t.Errorf("Unclassified = %v, want nil", got)
			}
			if got := Misplaced(arg); got != nil {
				t.Errorf("Misplaced = %v, want nil", got)
			}
		})
	}
}

// Unexported fields are inspected without calling Interface, which would panic.
func TestMissing_UnexportedFields(t *testing.T) {
	type hidden struct {
		p *ptrImpl `wire:"required"`
		i iface    `wire:"required"`
		v iface    `wire:"required"`
	}
	h := hidden{v: valImpl{}}
	if got, want := Missing(h), []string{"p", "i"}; !slices.Equal(got, want) {
		t.Errorf("Missing = %v, want %v", got, want)
	}
}

func TestUnclassified(t *testing.T) {
	type s struct {
		Good     *int `wire:"required"`
		Also     *int `wire:"optional"`
		Absent   *int
		Typo     *int `wire:"requried"`
		Empty    *int `wire:""`
		Options  *int `wire:"required,x"`
		Spaced   *int `wire:" required"`
		Upper    *int `wire:"Optional"`
		Other    *int `json:"other"`
		Scalar   int
		OKScalar int `wire:"optional"`
	}
	want := []string{"Absent", "Typo", "Empty", "Options", "Spaced", "Upper", "Other", "Scalar"}
	for name, arg := range map[string]any{"value": s{}, "pointer": &s{}} {
		if got := Unclassified(arg); !slices.Equal(got, want) {
			t.Errorf("%s: Unclassified = %v, want %v", name, got, want)
		}
	}
	if got := Unclassified(deps{}); !slices.Equal(got, []string{"U"}) {
		t.Errorf("Unclassified(deps{}) = %v, want [U]", got)
	}
}

func TestMisplaced(t *testing.T) {
	type s struct {
		Ptr      *int           `wire:"required"`
		Map      map[string]int `wire:"required"`
		Func     func()         `wire:"required"`
		Chan     chan int       `wire:"required"`
		Iface    iface          `wire:"required"`
		Slice    []int          `wire:"required"`
		Int      int            `wire:"required"`
		String   string         `wire:"required"`
		Bool     bool           `wire:"required"`
		Duration time.Duration  `wire:"required"`
		Struct   valImpl        `wire:"required"`
		Array    [2]int         `wire:"required"`
		OptSlice []int          `wire:"optional"`
		OptInt   int            `wire:"optional"`
		Untagged int
	}
	want := []string{"Slice", "Int", "String", "Bool", "Duration", "Struct", "Array"}
	for name, arg := range map[string]any{"value": s{}, "pointer": &s{}} {
		if got := Misplaced(arg); !slices.Equal(got, want) {
			t.Errorf("%s: Misplaced = %v, want %v", name, got, want)
		}
	}
	if got := Misplaced(deps{}); !reflect.DeepEqual(got, []string{"S"}) {
		t.Errorf("Misplaced(deps{}) = %v, want [S]", got)
	}
}
