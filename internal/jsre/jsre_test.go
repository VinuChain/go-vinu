// Copyright 2015 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// The go-ethereum library is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with the go-ethereum library. If not, see <http://www.gnu.org/licenses/>.

package jsre

import (
	"errors"
	"fmt"
	"io/ioutil"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
)

type testNativeObjectBinding struct {
	vm *goja.Runtime
}

type msg struct {
	Msg string
}

func (no *testNativeObjectBinding) TestMethod(call goja.FunctionCall) goja.Value {
	m := call.Argument(0).ToString().String()
	return no.vm.ToValue(&msg{m})
}

func newWithTestJS(t *testing.T, testjs string) (*JSRE, string) {
	dir, err := ioutil.TempDir("", "jsre-test")
	if err != nil {
		t.Fatal("cannot create temporary directory:", err)
	}
	if testjs != "" {
		if err := ioutil.WriteFile(path.Join(dir, "test.js"), []byte(testjs), os.ModePerm); err != nil {
			t.Fatal("cannot create test.js:", err)
		}
	}
	jsre := New(dir, os.Stdout)
	return jsre, dir
}

func TestExec(t *testing.T) {
	jsre, dir := newWithTestJS(t, `msg = "testMsg"`)
	defer os.RemoveAll(dir)

	err := jsre.Exec("test.js")
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
	val, err := jsre.Run("msg")
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
	if val.ExportType().Kind() != reflect.String {
		t.Errorf("expected string value, got %v", val)
	}
	exp := "testMsg"
	got := val.ToString().String()
	if exp != got {
		t.Errorf("expected '%v', got '%v'", exp, got)
	}
	jsre.Stop(false)
}

// Tests that New and the event loop don't set up the runtime at the same time. Only the
// race detector notices that.
func TestNew(t *testing.T) {
	for i := 0; i < 50; i++ {
		jsre := New("", os.Stdout)
		val, err := jsre.Run(`[loadScript, inspect, setTimeout, clearTimeout].every(function(f) { return f instanceof Function })`)
		if err != nil {
			t.Fatal(err)
		}
		if !val.ToBoolean() {
			t.Fatal("a built-in function is missing")
		}
		jsre.Stop(false)
	}
}

// Tests that the text of an exception is created on the event loop, because that can run
// JS code. The timer keeps the event loop busy, so the race detector notices it too.
func TestErrorText(t *testing.T) {
	const script = `
		calls = 0
		setInterval(function() { ticks++ }, 1)
		function fail() { throw {toString: function() { calls++; return "testMsg" }} }
		fail()`

	jsre := New("", os.Stdout)
	defer jsre.Stop(false)
	jsre.Set("ticks", 0)

	// The texts have to be the ones of goja
	var msg, trace string
	jsre.Do(func(vm *goja.Runtime) {
		_, err := compileAndRun(vm, "test.js", script)
		msg, trace = err.Error(), err.(*goja.Exception).String()
	})
	if !strings.HasPrefix(msg, "testMsg at ") || !strings.HasPrefix(trace, "testMsg\n\tat ") {
		t.Fatalf("unexpected texts %q and %q", msg, trace)
	}
	calls := func() int64 {
		val, err := jsre.Run("calls")
		if err != nil {
			t.Fatal(err)
		}
		return val.ToInteger()
	}
	compileErr := jsre.Compile("test.js", script)
	_, runErr := jsre.Run("fail()")

	before := calls()
	for i := 0; i < 20; i++ {
		if compileErr.Error() != msg || runErr.Error() != msg {
			t.Fatalf("wrong messages %q and %q, want %q", compileErr, runErr, msg)
		}
		if have := compileErr.(fmt.Stringer).String(); have != trace {
			t.Fatalf("wrong stack trace %q, want %q", have, trace)
		}
		time.Sleep(time.Millisecond)
	}
	if n := calls() - before; n != 0 {
		t.Errorf("reading the errors ran JS code %d times", n)
	}
}

// Tests that an error of a Go function can still be recognized after passing through JS.
func TestErrorCause(t *testing.T) {
	jsre := New("", os.Stdout)
	defer jsre.Stop(false)

	cause := errors.New("testMsg")
	jsre.Do(func(vm *goja.Runtime) {
		vm.Set("fail", MakeCallback(vm, func(Call) (goja.Value, error) { return nil, cause }))
	})
	if _, err := jsre.Run("fail()"); !errors.Is(err, cause) {
		t.Errorf("got %v, want %v", err, cause)
	}
}

func TestNatto(t *testing.T) {
	jsre, dir := newWithTestJS(t, `setTimeout(function(){msg = "testMsg"; done()}, 1);`)
	defer os.RemoveAll(dir)

	done := make(chan struct{})
	jsre.Set("done", func() { close(done) })
	err := jsre.Exec("test.js")
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("timer did not run")
	}
	val, err := jsre.Run("msg")
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
	if val.ExportType().Kind() != reflect.String {
		t.Errorf("expected string value, got %v", val)
	}
	exp := "testMsg"
	got := val.ToString().String()
	if exp != got {
		t.Errorf("expected '%v', got '%v'", exp, got)
	}
	jsre.Stop(false)
}

func TestBind(t *testing.T) {
	jsre := New("", os.Stdout)
	defer jsre.Stop(false)

	jsre.Set("no", &testNativeObjectBinding{vm: jsre.vm})

	_, err := jsre.Run(`no.TestMethod("testMsg")`)
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestLoadScript(t *testing.T) {
	jsre, dir := newWithTestJS(t, `msg = "testMsg"`)
	defer os.RemoveAll(dir)

	_, err := jsre.Run(`loadScript("test.js")`)
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
	val, err := jsre.Run("msg")
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
	if val.ExportType().Kind() != reflect.String {
		t.Errorf("expected string value, got %v", val)
	}
	exp := "testMsg"
	got := val.ToString().String()
	if exp != got {
		t.Errorf("expected '%v', got '%v'", exp, got)
	}
	jsre.Stop(false)
}
