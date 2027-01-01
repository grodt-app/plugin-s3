package main

import (
	"os"
	"testing"

	"github.com/grodt-app/grodt/sdk"
	"github.com/grodt-app/grodt/sdk/manifest"
)

// TestEveryManifestHandlerIsRegistered proves that the plugin registers every handler the manifest names, which is
// the check the core's start makes.
func TestEveryManifestHandlerIsRegistered(t *testing.T) {
	if err := sdk.Run(register, nil).CheckManifest("."); err != nil {
		t.Fatal(err)
	}
}

// The manifest reads as the core reads it, and declares the backup destination with its location settings and the
// plugin's settings, which are the fallback for a call that carries no location values.
func TestManifest(t *testing.T) {
	b, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Read("s3", b)
	if err != nil {
		t.Fatal(err)
	}
	destination, ok := m.BackupDestinations["bucket"]
	if !ok {
		t.Fatal("the manifest declares no backup destination bucket")
	}
	keys := []string{"bucketUrl", "accessKeyId", "secretAccessKey", "region"}
	for _, key := range keys {
		if _, ok := m.Settings[key]; !ok {
			t.Errorf("the manifest declares no setting %s", key)
		}
	}
	for _, key := range keys {
		if s := m.Settings[key]; s.Required != nil && *s.Required {
			t.Errorf("the setting %s is required", key)
		}
	}
	labels := map[string]string{
		"bucketUrl":       bucketURLSetting,
		"accessKeyId":     accessKeyIDSetting,
		"secretAccessKey": secretAccessKeySetting,
	}
	for key, want := range labels {
		if got := m.Settings[key].Label; got != want {
			t.Errorf("the setting %s has label %q, want %q", key, got, want)
		}
	}
	if s := m.Settings["secretAccessKey"]; s.Secret == nil || !*s.Secret {
		t.Error("the setting secretAccessKey is not secret")
	}

	for _, key := range keys {
		if _, ok := destination.LocationSettings[key]; !ok {
			t.Errorf("the backup destination declares no location setting %s", key)
		}
	}
	for _, key := range []string{"bucketUrl", "accessKeyId", "secretAccessKey"} {
		if s := destination.LocationSettings[key]; s.Required == nil || !*s.Required {
			t.Errorf("the location setting %s is not required", key)
		}
	}
	for key, want := range labels {
		if got := destination.LocationSettings[key].Label; got != want {
			t.Errorf("the location setting %s has label %q, want %q", key, got, want)
		}
	}
	if s := destination.LocationSettings["secretAccessKey"]; s.Secret == nil || !*s.Secret {
		t.Error("the location setting secretAccessKey is not secret")
	}
	if s, ok := destination.LocationSettings["region"]; !ok || (s.Required != nil && *s.Required) {
		t.Error("the location setting region must not be required")
	}
}

// connectionFor takes a call's four values from its location when it carries any, and never reads the plugin's
// settings then, so one location's bucket never mixes with another's.
func TestConnectionFor(t *testing.T) {
	settings := map[string]string{
		"bucketUrl":       "https://settings.example.com/settings-bucket",
		"accessKeyId":     "SETTINGSKEY",
		"secretAccessKey": "settings-secret",
		"region":          "settings-region",
	}
	tests := []struct {
		name     string
		location map[string]string
		want     connectionSettings
	}{
		{
			name: "location values",
			location: map[string]string{
				"bucketUrl":       "https://location.example.com/location-bucket",
				"accessKeyId":     "LOCATIONKEY",
				"secretAccessKey": "location-secret",
				"region":          "location-region",
			},
			want: connectionSettings{
				BucketURL:       "https://location.example.com/location-bucket",
				AccessKeyID:     "LOCATIONKEY",
				SecretAccessKey: "location-secret",
				Region:          "location-region",
			},
		},
		{
			name: "no location values",
			want: connectionSettings{
				BucketURL:       settings["bucketUrl"],
				AccessKeyID:     settings["accessKeyId"],
				SecretAccessKey: settings["secretAccessKey"],
				Region:          settings["region"],
			},
		},
		{
			name: "a location missing its region",
			location: map[string]string{
				"bucketUrl":       "https://location.example.com/location-bucket",
				"accessKeyId":     "LOCATIONKEY",
				"secretAccessKey": "location-secret",
			},
			want: connectionSettings{
				BucketURL:       "https://location.example.com/location-bucket",
				AccessKeyID:     "LOCATIONKEY",
				SecretAccessKey: "location-secret",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reads := 0
			got, err := connectionFor(tt.location, func(key string) (string, error) {
				reads++
				return settings[key], nil
			})
			if err != nil {
				t.Fatalf("connectionFor: %v", err)
			}
			if got != tt.want {
				t.Errorf("connectionFor = %+v, want %+v", got, tt.want)
			}
			if len(tt.location) > 0 && reads != 0 {
				t.Errorf("connectionFor read the plugin's settings %d times for a call with location values", reads)
			}
		})
	}
}
