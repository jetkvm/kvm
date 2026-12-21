package kvm

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

type fakeWakeTarget struct {
	states  []string
	calls   []string
	wakeErr error
}

func (f *fakeWakeTarget) GetUsbState() string {
	state := f.states[0]
	if len(f.states) > 1 {
		f.states = f.states[1:]
	}
	return state
}

func (f *fakeWakeTarget) WakeHost() error {
	f.calls = append(f.calls, "wake")
	return f.wakeErr
}

func (f *fakeWakeTarget) TapShift() error {
	f.calls = append(f.calls, "shift")
	return nil
}

func TestWakeHost(t *testing.T) {
	for _, tc := range []struct {
		name    string
		states  []string
		wakeErr error
		want    []string
		wantErr bool
	}{
		{"an active bus gets only the key", []string{"configured"}, nil, []string{"shift"}, false},
		{"a suspended bus gets the key after it resumes", []string{"suspended", "suspended", "configured"}, nil, []string{"wake", "shift"}, false},
		{"a bus that stays suspended gets no key", []string{"suspended"}, nil, []string{"wake"}, false},
		{"a refused wake signal sends no key", []string{"suspended"}, errors.New("refused"), []string{"wake"}, true},
		{"a detached bus gets nothing", []string{"not attached"}, nil, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := &fakeWakeTarget{states: tc.states, wakeErr: tc.wakeErr}
			err := wakeHost(target, 200*time.Millisecond, func() error { return nil })
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(target.calls, tc.want) {
				t.Errorf("calls = %v, want %v", target.calls, tc.want)
			}
		})
	}
}

func TestWakeHostSendsNoKeyWhenInputIsRefusedAfterTheResume(t *testing.T) {
	target := &fakeWakeTarget{states: []string{"suspended", "configured"}}
	refused := errors.New("a person has control")
	if err := wakeHost(target, 200*time.Millisecond, func() error { return refused }); !errors.Is(err, refused) {
		t.Errorf("err = %v, want %v", err, refused)
	}
	if !reflect.DeepEqual(target.calls, []string{"wake"}) {
		t.Errorf("calls = %v, want only the wake signal", target.calls)
	}
}
