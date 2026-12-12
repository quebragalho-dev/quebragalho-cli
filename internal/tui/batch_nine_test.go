package tui

import (
	"fmt"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"reflect"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func TestBatchNineContextStatusSimple(t *testing.T) {
	for _, tc := range []struct{ id string }{{"muse-spark-1.3-contributor"}, {"grok-4.7"}} {
		t.Run(tc.id, func(t *testing.T) {
			m := batchThreeLiveModel(t)
			m.modelName = tc.id
			m.modelPickerLiveByProvider["qg"][0].ID = tc.id
			for _, width := range []int{40, 57, 58, 79, 80, 99, 100, 120} {
				got := plainRender(t, m.statusLine(width))
				assertNotContains(t, got, "fallback/docs")
				assertNotContains(t, got, "ctx")
				assertNotContains(t, got, "janela")
				if lipgloss.Width(got) > width {
					t.Fatalf("width %d overflow: %q", width, got)
				}
			}
			n := int64(131072)
			m.modelPickerLiveByProvider["qg"][0].APIModel.ContextLength = &n
			assertContains(t, plainRender(t, m.statusLine(120)), "janela 131.1k")
			assertNotContains(t, plainRender(t, m.statusLine(120)), "fallback/docs")
		})
	}
}

func TestBatchNineProviderCommandsDiscoverable(t *testing.T) {
	help := formatGroupedCommandHelp()
	assertContains(t, help, "/connect (/login, /conectar)")
	assertContains(t, help, "/providers (/provider)")
	names := listCommandNames()
	for _, want := range []string{"/connect", "/login", "/conectar", "/providers", "/provider"} {
		if !stringSliceContains(names, want) {
			t.Errorf("command names miss %s", want)
		}
	}
	for token, want := range map[string]string{"/pro": "/providers", "/log": "/connect", "/con": "/connect"} {
		found := false
		for _, suggestion := range matchCommandSuggestions(token) {
			found = found || suggestion.Name == want
		}
		if !found {
			t.Errorf("%s should suggest %s", token, want)
		}
	}
}

func TestBatchNineProviderInputsGuideQGLogin(t *testing.T) {
	for _, pending := range []bool{false, true} {
		for _, input := range []string{"/provider", "/provider add", "/provider status", "/provider edit old", "/provider delete old", "/provider activate old", "/providers", "/PROVIDER add"} {
			t.Run(fmt.Sprintf("%s/pending=%v", input, pending), func(t *testing.T) {
				m := batchThreeLiveModel(t)
				m.pending = pending
				before := m.providerProfile
				saved := append(m.savedProviders[:0:0], m.savedProviders...)
				m.input.SetValue(input)
				updated, cmd := m.Update(testKey(tea.KeyEnter))
				next := updated.(model)
				if cmd != nil {
					t.Error("provider input returned executable work")
				}
				if next.picker != nil {
					t.Error("provider input opened management UI")
				}
				assertNotContains(t, plainRender(t, next.View()), "Provider setup")
				got := transcriptText(next.transcript)
				assertContains(t, got, "qg login")
				assertContains(t, got, "QG_API_KEY")
				assertContains(t, got, "QUEBRAGALHO_API_KEY")
				for _, unwanted := range []string{"Provider setup", "browse providers", "qg providers", "OPENAI_API_KEY", "ANTHROPIC_API_KEY"} {
					assertNotContains(t, got, unwanted)
				}
				if !reflect.DeepEqual(next.providerProfile, before) || !reflect.DeepEqual(next.savedProviders, saved) {
					t.Error("provider input mutated configuration")
				}
			})
		}
	}
}

func TestBatchNineDoctorFixGuidesLogin(t *testing.T) {
	m := batchThreeLiveModel(t)
	m.providerProfile.Name = ""
	m.providerName = ""
	m.provider = nil
	m.input.SetValue("/doctor fix")
	updated, cmd := m.Update(testKey(tea.KeyEnter))
	next := updated.(model)
	if cmd != nil {
		t.Error("doctor opened provider setup")
	}
	assertContains(t, transcriptText(next.transcript), "qg login")
}

func TestBatchNineModelPickerOffersConnectedProviders(t *testing.T) {
	m := batchThreeLiveModel(t)
	m.modelPickerLiveByProvider = nil
	m.providerProfile.Name = "qg"
	m.savedProviders = []config.ProviderProfile{m.providerProfile, {Name: "legacy", Model: "foreign-model", APIKey: "fixture"}}
	m.recentModels = []config.RecentModelEntry{{Provider: "legacy", Model: "foreign-model"}, {Provider: "gone", Model: "gone-model"}}
	p := m.newModelPicker()
	if p == nil {
		t.Fatal("expected model picker")
	}
	offered := false
	for _, item := range p.items {
		offered = offered || (item.OwnerProvider == "legacy" && item.Value == "foreign-model")
		if item.Value == "gone-model" {
			t.Errorf("recent model of a disconnected provider offered: %+v", item)
		}
	}
	if !offered {
		t.Fatalf("connected provider model missing from picker: %#v", p.items)
	}
}

func TestBatchNinePanelModelChoiceSwitchesToOtherProvider(t *testing.T) {
	for _, key := range []struct {
		name string
		msg  tea.KeyPressMsg
	}{
		{"enter", testKey(tea.KeyEnter)},
		{"alt+s", testKeyAltText("s")},
	} {
		t.Run(key.name, func(t *testing.T) {
			m := batchThreeLiveModel(t)
			m.providerName = "qg"
			m.providerProfile.Name = "qg"
			m.providerProfile.CatalogID = "qg"
			m.savedProviders = []config.ProviderProfile{
				{Name: "qg", CatalogID: "qg", Model: "muse-spark-1.3-contributor", APIKey: "fixture"},
				{Name: "legacy", Model: "foreign-model", APIKey: "fixture"},
			}
			var built []config.ProviderProfile
			m.newProvider = func(profile config.ProviderProfile) (qgruntime.Provider, error) {
				built = append(built, profile)
				return &fakeProvider{}, nil
			}
			m.picker = &commandPicker{kind: pickerModel, title: "Escolher modelo", panel: true, items: []pickerItem{{Value: "foreign-model", OwnerProvider: "legacy"}}}
			updated, _, handled := m.handlePanelKey(key.msg)
			if !handled {
				t.Fatal("panel key not handled")
			}
			next := updated
			if next.providerName != "legacy" || next.modelName != "foreign-model" {
				t.Fatalf("another-provider row switched session to %s/%s, want legacy/foreign-model", next.providerName, next.modelName)
			}
			if len(built) != 1 || built[0].Name != "legacy" || built[0].Model != "foreign-model" {
				t.Fatalf("provider factory built %#v, want the legacy profile with foreign-model", built)
			}
			if next.picker != nil {
				t.Fatal("a successful switch must close the picker")
			}
		})
	}
}

func TestBatchNineStaleModelChoiceCannotActivateProvider(t *testing.T) {
	for _, title := range []string{"Choose a model", "Escolher modelo"} {
		t.Run(title, func(t *testing.T) {
			m := batchThreeLiveModel(t)
			m.savedProviders = nil
			m.newProvider = func(config.ProviderProfile) (qgruntime.Provider, error) {
				t.Error("provider factory called")
				return &fakeProvider{}, nil
			}
			m.picker = &commandPicker{kind: pickerModel, title: title, effort: "invalid-level", items: []pickerItem{{Value: "foreign-model", OwnerProvider: "legacy"}}}
			updated, cmd := m.choosePicker()
			next := updated.(model)
			if cmd != nil || next.providerName != m.providerName || next.modelName != m.modelName {
				t.Error("stale choice changed provider/model")
			}
			assertContains(t, transcriptText(next.transcript)+next.transientNotice.text, "não está conectado")
		})
	}
}

func TestBatchNineTypedProviderReachesLogin(t *testing.T) {
	for _, input := range []string{"/provider", "/providers", "/provider add", "/provider status"} {
		t.Run(input, func(t *testing.T) {
			m := batchThreeLiveModel(t)
			m = typeRunes(t, m, input)
			updated, cmd := m.Update(testKey(tea.KeyEnter))
			next := updated.(model)
			if cmd != nil {
				t.Error("typed provider returned executable work")
			}
			assertContains(t, transcriptText(next.transcript), "qg login")
			if next.suggestionsActive() {
				t.Error("legacy command kept command palette open")
			}
		})
	}
}
