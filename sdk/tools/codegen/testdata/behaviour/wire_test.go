package wire

// This file is copied into the generated golden wire package by
// TestGeneratedBehaviour. It is not part of the codegen package.

import (
	"encoding/json"
	"strings"
	"testing"
)

// decode reports whether doc is a valid T: strict decoding, then Validate.
func decode[T interface{ Validate() error }](doc string) (T, error) {
	var v T
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		return v, err
	}
	return v, v.Validate()
}

const validThing = `{"id": "ab", "version": "0.1", "tags": ["x"], "on": false}`

// with returns validThing with extra members added.
func with(members string) string {
	return strings.TrimSuffix(validThing, "}") + ", " + members + "}"
}

func TestThingAccepts(t *testing.T) {
	for _, doc := range []string{
		validThing,
		`{"id": "ab", "version": "0.1", "tags": [], "on": true}`,
		with(`"color": "light-blue"`),
		with(`"shade": "deep"`),
		with(`"size": {"w": 0}`),
		with(`"size": {"w": 4096, "h": 1}`),
		with(`"count": 1`),
		with(`"count": 600000`),
		with(`"ratio": -1`),
		with(`"ratio": 0.5`),
		with(`"level": 3`),
		with(`"payload": null`),
		with(`"payload": {"any": [1, "x", null]}`),
		with(`"raw": "text"`),
		with(`"parts": [{"url": "http://a.b/c"}]`),
		with(`"colors": ["red", "private", "dark_green"]`),
		with(`"meta": {"k": null, "j": {"x": 1}}`),
		with(`"empty": {}`),
		`{"id": "abcdefgh", "version": "0.1", "tags": ["éééé"], "on": false}`,
	} {
		if _, err := decode[Thing](doc); err != nil {
			t.Errorf("%s: %v", doc, err)
		}
	}
}

func TestThingRejects(t *testing.T) {
	for _, doc := range []string{
		// required
		`{"version": "0.1", "tags": [], "on": false}`,
		`{"id": "ab", "tags": [], "on": false}`,
		`{"id": "ab", "version": "0.1", "on": false}`,
		`{"id": "ab", "version": "0.1", "tags": []}`,
		// null is not a value of any typed field
		`{"id": null, "version": "0.1", "tags": [], "on": false}`,
		`{"id": "ab", "version": "0.1", "tags": null, "on": false}`,
		`{"id": "ab", "version": "0.1", "tags": [null], "on": false}`,
		with(`"color": null`),
		with(`"colors": [null]`),
		with(`"size": null`),
		with(`"empty": null`),
		`null`,
		// additionalProperties false, exact names only
		with(`"extra": 1`),
		with(`"ID": "ab"`),
		with(`"size": {"w": 1, "d": 2}`),
		with(`"parts": [{"url": "a:b", "x": 1}]`),
		with(`"empty": {"x": 1}`),
		// enum
		with(`"color": "blue"`),
		with(`"shade": "PALE"`),
		with(`"colors": ["red", "green"]`),
		// const
		`{"id": "ab", "version": "0.2", "tags": [], "on": false}`,
		with(`"level": 4`),
		// string bounds, counted in code points
		`{"id": "a", "version": "0.1", "tags": [], "on": false}`,
		`{"id": "abcdefghi", "version": "0.1", "tags": [], "on": false}`,
		`{"id": "ab", "version": "0.1", "tags": ["ééééé"], "on": false}`,
		// pattern
		`{"id": "Ab", "version": "0.1", "tags": [], "on": false}`,
		with(`"parts": [{"url": "HTTP://A"}]`),
		// array bounds
		`{"id": "ab", "version": "0.1", "tags": ["a", "b", "c"], "on": false}`,
		with(`"colors": ["red", "red", "red", "red"]`),
		// numeric bounds
		with(`"count": 0`),
		with(`"count": 600001`),
		with(`"ratio": 1.01`),
		with(`"ratio": -2`),
		with(`"size": {"w": -1}`),
		with(`"size": {"w": 1, "h": 5000}`),
		with(`"count": 1.5`),
		// types
		with(`"on": "yes"`),
		`{"id": 1, "version": "0.1", "tags": [], "on": false}`,
		`[]`,
		// required inside nested objects
		with(`"size": {"h": 1}`),
		with(`"parts": [{}]`),
	} {
		if _, err := decode[Thing](doc); err == nil {
			t.Errorf("%s: accepted", doc)
		}
	}
}

// TestValidateInProcess checks values built in Go, with no JSON in between.
func TestValidateInProcess(t *testing.T) {
	ok := Thing{ID: "ab", Version: SchemaVersionValue, Tags: []string{}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	shade := ThingShade("dark")
	for name, v := range map[string]Thing{
		"nil required slice": {ID: "ab", Version: SchemaVersionValue},
		"bad optional enum":  {ID: "ab", Version: SchemaVersionValue, Tags: []string{}, Shade: &shade},
		"bad nested":         {ID: "ab", Version: SchemaVersionValue, Tags: []string{}, Parts: []ThingPartsItem{{URL: "A"}}},
	} {
		if err := v.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	var a Alias = ok
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestEnumsAndScalars(t *testing.T) {
	for _, c := range []Color{ColorRed, ColorLightBlue, ColorDarkGreen, ColorPrivate} {
		if err := c.Validate(); err != nil {
			t.Error(err)
		}
	}
	if ModePrivate != "private" || ModePublic != "public" || ThingShadePale != "pale" || ThingShadeDeep != "deep" {
		t.Error("enum constants")
	}
	if Color("x").Validate() == nil || Count(0).Validate() == nil || Ratio(2).Validate() == nil || Name("A").Validate() == nil {
		t.Error("scalar validate accepted a bad value")
	}
	if Ratio(1.5).Validate() != nil || Count(1).Validate() != nil || Flag(true).Validate() != nil {
		t.Error("scalar validate rejected a good value")
	}
	if _, err := decode[Colors](`["red","red","red","red"]`); err == nil {
		t.Error("Colors maxItems")
	}
	if _, err := decode[Bag](`null`); err == nil {
		t.Error("Bag null")
	}
	if _, err := decode[Empty](`{"a": 1}`); err == nil {
		t.Error("Empty with a key")
	}
	if _, err := decode[SchemaVersion](`null`); err == nil {
		t.Error("SchemaVersion null")
	}
}

func TestRoundTrip(t *testing.T) {
	v, err := decode[Thing](validThing)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"id":"ab","version":"0.1","tags":["x"],"on":false}`; got != want {
		t.Errorf("marshal = %s, want %s", got, want)
	}
}

// TestErrorsDoNotEchoValues keeps labelled data such as a prompt out of
// validation errors, which reach logs.
func TestErrorsDoNotEchoValues(t *testing.T) {
	for _, doc := range []string{
		`{"id": "secretvalue", "version": "0.1", "tags": [], "on": false}`,
		`{"id": "ab", "version": "secretvalue", "tags": [], "on": false}`,
		with(`"color": "secretvalue"`),
		with(`"parts": [{"url": "secretvalue!"}]`),
	} {
		_, err := decode[Thing](doc)
		if err == nil || strings.Contains(err.Error(), "secretvalue") {
			t.Errorf("%s: error %v", doc, err)
		}
	}
}
