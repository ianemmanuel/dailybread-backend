package ports

import (
	"context"
	"reflect"
	"testing"
)

// Every question to a module that is not wired fails: none is answered with a
// zero value that could read as "nothing is wrong".
func TestUnwiredDependenciesFail(t *testing.T) {
	v := reflect.ValueOf(Unset{})
	for i := range v.NumMethod() {
		m := v.Method(i)
		in := make([]reflect.Value, m.Type().NumIn())
		for j := range in {
			in[j] = reflect.Zero(m.Type().In(j))
		}
		in[0] = reflect.ValueOf(context.Background())
		out := m.Call(in)
		if err, _ := out[len(out)-1].Interface().(error); err == nil {
			t.Errorf("%s answered", v.Type().Method(i).Name)
		}
	}
}
