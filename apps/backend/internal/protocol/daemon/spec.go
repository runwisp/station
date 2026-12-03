// SPDX-FileCopyrightText: PoppyCake, s.r.o.
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"encoding/json"
	"maps"
	"slices"
)

// A task's script is stored as the dashboard's editor writes it. For the
// shell, compose and config types that is the runwisp.v1 spec itself; a
// container's and an HTTP request's differ (env as a list, every block with
// its enabled flag and the editor's bookkeeping, a "none"/"formData" body
// kind), so WireSpec and StoredScript convert those two at the hub.
// Hand-maintained: gen-daemon-types.sh keeps this file.

type storedKeyValue struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type storedContainer struct {
	Script     string           `json:"script"`
	BaseImage  string           `json:"baseImage,omitempty"`
	Blocks     []storedBlock    `json:"blocks,omitempty"`
	Env        []storedKeyValue `json:"env,omitempty"`
	Volumes    []storedVolume   `json:"volumes,omitempty"`
	Ports      []PortMapping    `json:"ports,omitempty"`
	Dockerfile string           `json:"dockerfile,omitempty"`
}

type storedBlock struct {
	Label      string `json:"label"`
	Dockerfile string `json:"dockerfile"`
	Enabled    bool   `json:"enabled"`
}

type storedVolume struct {
	Host      string `json:"host"`
	Container string `json:"container"`
	ReadOnly  bool   `json:"readonly"`
}

type storedHTTP struct {
	Method  string           `json:"method"`
	URL     string           `json:"url"`
	Headers []storedKeyValue `json:"headers,omitempty"`
	Body    *storedHTTPBody  `json:"body,omitempty"`
}

type storedHTTPBody struct {
	Kind   string           `json:"kind"`
	JSON   string           `json:"json,omitempty"`
	Fields []storedKeyValue `json:"fields,omitempty"`
}

const (
	storedBodyNone = "none"
	storedBodyForm = "formData"
)

// WireSpec is the runwisp.v1 spec for a stored script. One it can't read goes
// out as stored, for the daemon to refuse.
func WireSpec(script json.RawMessage) json.RawMessage {
	var out any
	switch specType(script) {
	case "container":
		var c storedContainer
		if json.Unmarshal(script, &c) != nil {
			return script
		}
		out = c.wire()
	case "http":
		var h storedHTTP
		if json.Unmarshal(script, &h) != nil {
			return script
		}
		out = h.wire()
	default:
		return script
	}
	data, _ := json.Marshal(out) // plain data
	return data
}

// StoredScript is the stored form of a runwisp.v1 spec a daemon sent. One it
// can't read is kept as sent.
func StoredScript(spec json.RawMessage) json.RawMessage {
	var out any
	switch specType(spec) {
	case "container":
		var c ContainerSpec
		if json.Unmarshal(spec, &c) != nil {
			return spec
		}
		out = storedContainerOf(c)
	case "http":
		var h HTTPSpec
		if json.Unmarshal(spec, &h) != nil {
			return spec
		}
		out = storedHTTPOf(h)
	default:
		return spec
	}
	data, _ := json.Marshal(out) // plain data
	return data
}

func specType(raw json.RawMessage) string {
	var head struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(raw, &head)
	return head.Type
}

func (c storedContainer) wire() ContainerSpec {
	s := ContainerSpec{Type: "container", Script: c.Script, Ports: c.Ports, Dockerfile: c.Dockerfile}
	// The editor keeps the image and blocks next to a raw Dockerfile, which
	// replaces them; the wire takes one or the other.
	if c.Dockerfile == "" {
		s.BaseImage = c.BaseImage
	}
	for _, b := range c.Blocks {
		if b.Enabled && c.Dockerfile == "" {
			s.Blocks = append(s.Blocks, DockerfileBlock{Label: b.Label, Dockerfile: b.Dockerfile})
		}
	}
	if len(c.Env) > 0 {
		s.Env = make(map[string]string, len(c.Env))
		for _, kv := range c.Env {
			s.Env[kv.Key] = kv.Value // a later entry wins, as in the run's env
		}
	}
	for _, v := range c.Volumes {
		s.Volumes = append(s.Volumes, VolumeMount(v))
	}
	return s
}

// storedContainerOf carries "type" too: a stored script is the whole spec.
func storedContainerOf(s ContainerSpec) any {
	c := storedContainer{Script: s.Script, BaseImage: s.BaseImage, Ports: s.Ports, Dockerfile: s.Dockerfile}
	for _, b := range s.Blocks {
		c.Blocks = append(c.Blocks, storedBlock{Label: b.Label, Dockerfile: b.Dockerfile, Enabled: true})
	}
	for _, k := range slices.Sorted(maps.Keys(s.Env)) {
		c.Env = append(c.Env, storedKeyValue{Key: k, Value: s.Env[k]})
	}
	for _, v := range s.Volumes {
		c.Volumes = append(c.Volumes, storedVolume(v))
	}
	return struct {
		Type string `json:"type"`
		storedContainer
	}{"container", c}
}

func (h storedHTTP) wire() HTTPSpec {
	s := HTTPSpec{Type: "http", Method: h.Method, URL: h.URL}
	for _, kv := range h.Headers {
		s.Headers = append(s.Headers, KeyValue(kv))
	}
	if b := h.Body; b != nil {
		switch b.Kind {
		case storedBodyNone, "":
		default: // json, and anything newer goes as is for the daemon to judge
			s.Body = &HTTPBody{Kind: HTTPBodyKind(b.Kind), Json: b.JSON}
			if b.Kind == storedBodyForm {
				s.Body.Kind = HTTPBodyKindForm
			}
			for _, kv := range b.Fields {
				s.Body.Fields = append(s.Body.Fields, KeyValue(kv))
			}
		}
	}
	return s
}

func storedHTTPOf(s HTTPSpec) any {
	h := storedHTTP{Method: s.Method, URL: s.URL}
	for _, kv := range s.Headers {
		h.Headers = append(h.Headers, storedKeyValue(kv))
	}
	if b := s.Body; b != nil {
		h.Body = &storedHTTPBody{Kind: string(b.Kind), JSON: b.Json}
		if b.Kind == HTTPBodyKindForm {
			h.Body.Kind = storedBodyForm
		}
		for _, kv := range b.Fields {
			h.Body.Fields = append(h.Body.Fields, storedKeyValue(kv))
		}
	}
	return struct {
		Type string `json:"type"`
		storedHTTP
	}{"http", h}
}
