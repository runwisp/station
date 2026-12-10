package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

func TestValidateScriptRefuses(t *testing.T) {
	for name, tc := range map[string]struct{ script, want string }{
		"missing":             {``, "needs a script"},
		"null":                {`null`, "needs a script"},
		"string":              {`"just a string"`, "JSON object"},
		"number field":        {`{"script":123}`, "type is required"},
		"no type":             {`{"script":"echo hi","baseImage":"alpine:3"}`, "type is required"},
		"unknown type":        {`{"type":"kontainer","script":"echo hi","baseImage":"alpine:3"}`, `type "kontainer"`},
		"script not a string": {`{"type":"container","script":123,"baseImage":"alpine:3"}`, "script must be a string"},
		"unknown field":       {`{"type":"container","script":"echo hi","baseImage":"alpine:3","bogus":42}`, `no field "bogus"`},
		"container no script": {`{"type":"container","baseImage":"alpine:3"}`, "script must not be empty"},
		"container blank":     {`{"type":"container","script":"  \n","baseImage":"alpine:3"}`, "script must not be empty"},
		"container neither":   {`{"type":"container","script":"echo hi"}`, "baseImage or a dockerfile"},
		"blocks without base": {`{"type":"container","script":"echo hi","blocks":[{"label":"x","dockerfile":"RUN true","enabled":true}]}`, "baseImage or a dockerfile"},
		"env empty key":       {`{"type":"container","script":"x","baseImage":"alpine","env":[{"key":"","value":"v"}]}`, "env[0].key"},
		"volume no host":      {`{"type":"container","script":"x","baseImage":"alpine","volumes":[{"host":"","container":"/d"}]}`, "volumes[0].host"},
		"volume no container": {`{"type":"container","script":"x","baseImage":"alpine","volumes":[{"host":"/d","container":" "}]}`, "volumes[0].container"},
		"port out of range":   {`{"type":"container","script":"x","baseImage":"alpine","ports":[{"host":80,"container":99999}]}`, "ports[0].container"},
		"port blank":          {`{"type":"container","script":"x","baseImage":"alpine","ports":[{"host":null,"container":80}]}`, "ports[0].host"},
		"port protocol":       {`{"type":"container","script":"x","baseImage":"alpine","ports":[{"host":80,"container":80,"protocol":"sctpx"}]}`, `ports[0].protocol must be one of tcp, udp, sctp, not "sctpx"`},
		"shell wrong field":   {`{"type":"shell","command":"echo hi"}`, `no field "command"`},
		"shell empty":         {`{"type":"shell","script":""}`, "script must not be empty"},
		"shell relative":      {`{"type":"shell","script":"x","shell":"bash"}`, "absolute path"},
		"shell umask":         {`{"type":"shell","script":"x","umask":"0;rm"}`, "umask"},
		"shell envBase":       {`{"type":"shell","script":"x","envBase":"dirty"}`, "envBase"},
		"http method":         {`{"type":"http","method":"FETCH","url":"https://x"}`, "method"},
		"http no url":         {`{"type":"http","method":"GET","url":""}`, "url must not be empty"},
		"http header":         {`{"type":"http","method":"GET","url":"https://x","headers":[{"key":"","value":"v"}]}`, "headers[0].key"},
		"http body kind":      {`{"type":"http","method":"POST","url":"https://x","body":{"kind":"xml"}}`, "body.kind"},
		"compose no file":     {`{"type":"compose","file":"","projectName":"p","mode":"stack"}`, "file must not be empty"},
		"compose mode":        {`{"type":"compose","file":"c.yml","projectName":"p","mode":"up"}`, "mode"},
		"compose no service":  {`{"type":"compose","file":"c.yml","projectName":"p","mode":"run"}`, "service must not be empty in run mode"},
		"compose exec":        {`{"type":"compose","file":"c.yml","projectName":"p","mode":"exec","service":"web"}`, "command must not be empty"},
		"config no name":      {`{"type":"config"}`, "taskName"},
	} {
		t.Run(name, func(t *testing.T) {
			err := validateScript(json.RawMessage(tc.script))
			if !errors.Is(err, ErrInvalidScript) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want ErrInvalidScript containing %q", err, tc.want)
			}
		})
	}
}

// What the dashboard's editor saves, the editor's bookkeeping and the
// Dockerfile it assembles next to the image included.
func TestValidateScriptAccepts(t *testing.T) {
	for name, script := range map[string]string{
		"editor container": `{"type":"container","script":"#!/bin/sh\necho hi","baseImage":"ubuntu",` +
			`"blocks":[{"id":"pkg-curl","reason":"Detected","enabled":true,"autoDetected":true,"modified":false,"pinned":false,` +
			`"label":"Install curl","dockerfile":"apt-get install -y curl","managedPackages":{"apt":"curl"}}],` +
			`"env":[{"key":"K","value":""}],"volumes":[{"host":"/data","container":"/data","readonly":true}],` +
			`"ports":[{"host":8080,"container":80,"protocol":"udp"}],"dockerfile":"FROM ubuntu:24.04\nCMD [\"/task/script.sh\"]"}`,
		"raw dockerfile":  `{"type":"container","script":"echo hi","dockerfile":"FROM alpine:3"}`,
		"shell":           `{"type":"shell","script":"echo hi","shell":"/bin/bash","workingDir":"/srv","umask":"022","envBase":"clean"}`,
		"http":            `{"type":"http","method":"POST","url":"https://x","headers":[{"key":"A","value":"b"}],"body":{"kind":"formData","fields":[{"key":"f","value":"v"}]}}`,
		"http no body":    `{"type":"http","method":"GET","url":"https://x","body":{"kind":"none"}}`,
		"compose stack":   `{"type":"compose","file":"c.yml","projectName":"","mode":"stack","pull":"always"}`,
		"compose exec":    `{"type":"compose","file":"c.yml","projectName":"p","service":"web","mode":"exec","command":"ls"}`,
		"config resend":   `{"type":"config","taskName":"backup"}`,
		"padded":          "  \n" + `{"type":"shell","script":"x"}`,
		"generic default": string(testScript),
	} {
		if err := validateScript(json.RawMessage(script)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The API refuses a script on create and on update, but leaves an update
// that doesn't send one alone.
func TestTaskWritesValidateTheScript(t *testing.T) {
	svc, repo, _ := newService()
	ctx := context.Background()
	seedRunner(t, repo, "org-1", "r")
	bad := json.RawMessage(`{"type":"shell","command":"echo hi"}`)
	if _, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "a", Kind: domain.KindTask, Script: bad}); !errors.Is(err, ErrInvalidScript) {
		t.Fatalf("create: err = %v, want ErrInvalidScript", err)
	}
	created, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "a", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateTask(ctx, "org-1", created.Task.ID, UpdateTaskInput{Script: &bad}); !errors.Is(err, ErrInvalidScript) {
		t.Fatalf("update: err = %v, want ErrInvalidScript", err)
	}
	desc := "d"
	if _, err := svc.UpdateTask(ctx, "org-1", created.Task.ID, UpdateTaskInput{Description: &desc}); err != nil {
		t.Fatalf("update without a script: %v", err)
	}
}

var containerScript = json.RawMessage(`{"type":"container","script":"echo hi","baseImage":"alpine"}`)

// seedCapableRunner seeds a runner whose newest connection said whether it
// can run containers.
func seedCapableRunner(t *testing.T, repo *fakeRepoFor, runnerID string, container bool) {
	t.Helper()
	r, _, _ := repo.Open(context.Background(), "org-1")
	reason := "docker backend unavailable"
	r.(*fakeRepo).s.runners[runnerID] = domain.Runner{ID: runnerID, Enabled: true, Capabilities: &domain.RunnerCapabilities{
		Shell:     domain.BackendCapability{Available: true},
		Container: domain.BackendCapability{Available: container, Reason: &reason},
	}}
}

func TestCreateRefusesARunnerThatCantRunTheScript(t *testing.T) {
	svc, repo, _ := newService()
	ctx := context.Background()
	seedCapableRunner(t, repo, "docker-box", true)
	seedCapableRunner(t, repo, "bare-metal", false)
	seedRunner(t, repo, "org-1", "new") // never connected: may gain it

	for _, runners := range [][]string{{"bare-metal"}, {"docker-box", "bare-metal"}} {
		_, err := svc.CreateTask(ctx, "org-1", CreateTaskInput{RunnerIDs: runners, Name: "c", Kind: domain.KindTask, Script: containerScript})
		if !errors.Is(err, ErrRunnerCantRun) || !strings.Contains(err.Error(), "runner bare-metal can't run container scripts: docker backend unavailable") {
			t.Fatalf("%v: err = %v, want ErrRunnerCantRun naming bare-metal", runners, err)
		}
	}
	// (The fake repo keeps a refused create's copies: a fresh name.)
	out, err := svc.CreateTask(ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"docker-box", "new"}, Name: "c2", Kind: domain.KindTask, Script: containerScript})
	if err != nil {
		t.Fatalf("capable and unknown runners: %v", err)
	}

	// A shell task on bare-metal can't be switched to a container either.
	shell, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"bare-metal"}, Name: "s", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateTask(ctx, "org-1", shell.Task.ID, UpdateTaskInput{Script: &containerScript}); !errors.Is(err, ErrRunnerCantRun) {
		t.Fatalf("update: err = %v, want ErrRunnerCantRun", err)
	}
	// An edit that keeps the script is not refused.
	desc := "d"
	if _, err := svc.UpdateTask(ctx, "org-1", out[0].Task.ID, UpdateTaskInput{Script: &containerScript, Description: &desc}); err != nil {
		t.Fatalf("update on a capable runner: %v", err)
	}
}
