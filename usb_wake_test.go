package kvm

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

type fakeWakeTarget struct {
	states    []string
	suspended bool
	resumes   bool
	calls     []string
	wakeErr   error
	shiftErr  error
}

func (f *fakeWakeTarget) GetUsbState() string {
	state := f.states[0]
	if len(f.states) > 1 {
		f.states = f.states[1:]
	}
	return state
}

func (f *fakeWakeTarget) IsBusSuspended() bool { return f.suspended }

func (f *fakeWakeTarget) WakeHost() error {
	f.calls = append(f.calls, "wake")
	if f.resumes {
		f.suspended = false
	}
	return f.wakeErr
}

func (f *fakeWakeTarget) TapShift() error {
	f.calls = append(f.calls, "shift")
	return f.shiftErr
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

func TestWakeHostWakesAComputerThatSleepsWithAConfiguredBus(t *testing.T) {
	notRead := errors.New("the host did not take the Shift press")
	for _, tc := range []struct {
		name   string
		target fakeWakeTarget
		want   []string
	}{
		{"the bus stays suspended", fakeWakeTarget{suspended: true}, []string{"wake"}},
		{"the bus resumes", fakeWakeTarget{suspended: true, resumes: true}, []string{"wake", "shift"}},
		{"the bus resumes before the host reads reports", fakeWakeTarget{suspended: true, resumes: true, shiftErr: notRead}, []string{"wake", "shift"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := tc.target
			target.states = []string{"configured"}
			if err := wakeHost(&target, 100*time.Millisecond, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(target.calls, tc.want) {
				t.Errorf("calls = %v, want %v", target.calls, tc.want)
			}
		})
	}
}

func TestWakeHostReportsAKeyThatAnActiveHostDidNotTake(t *testing.T) {
	target := &fakeWakeTarget{states: []string{"configured"}, shiftErr: errors.New("not taken")}
	if err := wakeHost(target, 100*time.Millisecond, func() error { return nil }); err == nil {
		t.Error("wakeHost reported success")
	}
}
