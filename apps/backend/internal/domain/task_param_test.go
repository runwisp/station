package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestInputDefinitionValidate(t *testing.T) {
	cases := []struct {
		name    string
		def     InputDefinition
		wantErr bool
	}{
		{"empty ok", InputDefinition{}, false},
		{"known kind and type", InputDefinition{"x": {Kind: TaskParamEnv, Type: TaskParamTypeString}}, false},
		{"unknown kind", InputDefinition{"x": {Kind: "bogus"}}, true},
		{"unknown type", InputDefinition{"x": {Type: "bogus"}}, true},
		{"empty choices", InputDefinition{"x": {Choices: []string{}}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.def.Validate()
			if (err != nil) != c.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, c.wantErr)
			}
		})
	}
}

func TestInputDefinitionValidateValues(t *testing.T) {
	def := InputDefinition{
		"count":  {Type: TaskParamTypeNumber},
		"choice": {Choices: []string{"a", "b"}},
		"custom": {Choices: []string{"a", "b"}, AllowCustom: true},
	}
	cases := []struct {
		name    string
		values  InputValues
		wantErr bool
	}{
		{"valid number", InputValues{"count": "42"}, false},
		{"invalid number", InputValues{"count": "nope"}, true},
		{"undeclared key is left alone", InputValues{"missing": "x"}, false},
		{"value in choices", InputValues{"choice": "a"}, false},
		{"value outside choices rejected", InputValues{"choice": "z"}, true},
		{"value outside choices allowed with allowCustom", InputValues{"custom": "z"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := def.ValidateValues(c.values)
			if (err != nil) != c.wantErr {
				t.Errorf("ValidateValues() error = %v, wantErr %v", err, c.wantErr)
			}
		})
	}
}

func TestInputDefinitionMissingRequired(t *testing.T) {
	dflt := "d"
	def := InputDefinition{
		"needed":     {Required: true},
		"hasDefault": {Required: true, Default: &dflt},
		"optional":   {Required: false},
	}
	missing := def.MissingRequired(InputValues{})
	if len(missing) != 1 || missing[0] != "needed" {
		t.Errorf("MissingRequired() = %v, want [\"needed\"]", missing)
	}
	if got := def.MissingRequired(InputValues{"needed": "x"}); len(got) != 0 {
		t.Errorf("MissingRequired() with value supplied = %v, want none", got)
	}
}

func TestMergeInputValues(t *testing.T) {
	if got := MergeInputValues(nil, nil); got != nil {
		t.Errorf("MergeInputValues(nil, nil) = %v, want nil", got)
	}
	base := InputValues{"a": "1", "b": "2"}
	override := InputValues{"b": "override"}
	got := MergeInputValues(base, override)
	want := InputValues{"a": "1", "b": "override"}
	if len(got) != len(want) || got["a"] != want["a"] || got["b"] != want["b"] {
		t.Errorf("MergeInputValues() = %v, want %v", got, want)
	}
}

func TestInputDefinitionKeysInDeclarationOrder(t *testing.T) {
	def := InputDefinition{"b": {Order: 1}, "a": {Order: 2}, "z": {}, "c": {}}
	if got := def.Keys(); strings.Join(got, ",") != "c,z,b,a" {
		t.Fatalf("keys = %v, want c,z (unordered, by name), then b, a", got)
	}
}

func TestIsConfigScript(t *testing.T) {
	if !IsConfigScript(json.RawMessage(`{"type":"config","taskName":"x"}`)) {
		t.Error("config reference not recognised")
	}
	if IsConfigScript(json.RawMessage(`{"type":"shell","script":"true"}`)) || IsConfigScript(nil) {
		t.Error("a station script read as config")
	}
}
