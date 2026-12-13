package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/aryan-binazir/ride-home-router/internal/models"
)

func TestPlannerDriverPagePreservesOffPageSelectionInCompactForm(t *testing.T) {
	h, store := newTestPageHandler(t)
	var last int64
	for i := 1; i <= 70; i++ {
		driver, err := store.Drivers().Create(t.Context(), &models.Driver{Name: fmt.Sprintf("Driver %03d", i), Address: "1 Test St", VehicleCapacity: 4})
		if err != nil {
			t.Fatal(err)
		}
		last = driver.ID
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/planner/drivers", strings.NewReader(fmt.Sprintf("driver_ids=%d", last)))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.HandlePlannerPicker(w, r)
	body := w.Body.String()
	if w.Code != 200 || strings.Contains(body, "<html") || strings.Contains(body, "Driver 070") || strings.Count(body, `class="select-row"`) != 50 || strings.Count(body, `name="driver_ids"`) != 51 {
		t.Fatalf("unexpected bounded selection response: status=%d bytes=%d", w.Code, len(body))
	}
	if !strings.Contains(body, fmt.Sprintf(`value="%d" data-capacity="4" checked`, last)) {
		t.Fatal("off-page driver selection/capacity was lost")
	}
}

func TestPickerEndpointsEnforceSelectionLimitAfterDeduplication(t *testing.T) {
	h, _ := newTestPageHandler(t)
	ids := make([]string, 501)
	for i := range ids {
		ids[i] = fmt.Sprint(i + 1)
	}
	for _, endpoint := range []struct {
		path, field string
		handle      http.HandlerFunc
	}{
		{"/api/v1/planner/participants", "participant_ids", h.HandlePlannerPicker},
		{"/api/v1/planner/drivers", "driver_ids", h.HandlePlannerPicker},
		{"/api/v1/planner/vehicle-assignments", "driver_ids", h.HandleVehicleAssignments},
	} {
		t.Run(endpoint.path, func(t *testing.T) {
			for _, test := range []struct {
				name   string
				values []string
				status int
			}{
				{"too many distinct ids", ids, http.StatusBadRequest},
				{"duplicates and invalid ids do not count", append(append([]string{}, ids[:500]...), "1", "invalid", "0"), http.StatusOK},
			} {
				t.Run(test.name, func(t *testing.T) {
					w := postForm(t, endpoint.path, url.Values{endpoint.field: test.values}, func(w http.ResponseWriter, r *http.Request) {
						r.Header.Set("HX-Request", "true")
						endpoint.handle(w, r)
					})
					if w.Code != test.status || test.status == http.StatusBadRequest && !strings.Contains(w.Body.String(), "Choose no more than 500 people.") {
						t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
					}
				})
			}
		})
	}
}

func TestPickerSelectAllEnforcesSelectionLimit(t *testing.T) {
	h, store := newTestPageHandler(t)
	for i := range 501 {
		name := fmt.Sprintf("Person %03d", i)
		if _, err := store.Participants().Create(t.Context(), &models.Participant{Name: name, Address: "1 Test St"}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Drivers().Create(t.Context(), &models.Driver{Name: name, Address: "1 Test St", VehicleCapacity: 4}); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"participants", "drivers"} {
		w := postForm(t, "/api/v1/planner/"+kind, url.Values{"select": {"all"}}, h.HandlePlannerPicker)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Choose no more than 500 people.") {
			t.Fatalf("%s: status=%d body=%s", kind, w.Code, w.Body.String())
		}
	}
}

func TestPickerPagesSearchAndLabelMatchesAcrossTheWholeRoster(t *testing.T) {
	for _, kind := range []string{"participants", "drivers"} {
		t.Run(kind, func(t *testing.T) {
			h, store := newTestPageHandler(t)
			field := strings.TrimSuffix(kind, "s") + "_ids"
			label := func(name string, ids []int64) string {
				created, err := store.Labels().Create(t.Context(), &models.Label{Name: name})
				if err == nil && kind == "participants" {
					err = store.Labels().AddLabelToParticipants(t.Context(), created.ID, ids)
				} else if err == nil {
					err = store.Labels().AddLabelToDrivers(t.Context(), created.ID, ids)
				}
				if err != nil {
					t.Fatal(err)
				}
				return fmt.Sprint(created.ID)
			}
			var matches []int64
			for i := range 110 {
				matches = append(matches, seedRosterReadPerson(t, store, kind, fmt.Sprintf("Match %03d", i), "1 Maple Avenue"))
			}
			var others []int64
			for i := range 5 {
				others = append(others, seedRosterReadPerson(t, store, kind, fmt.Sprintf("Other label %d", i), "2 Maple Avenue"))
			}
			seedRosterReadPerson(t, store, kind, "Match unlabelled", "3 Maple Avenue")
			elsewhere := seedRosterReadPerson(t, store, kind, "Match elsewhere", "4 Oak Road")
			deleted := seedRosterReadPerson(t, store, kind, "Match 000 deleted", "5 Maple Avenue")
			first := label("First", append(slices.Clone(matches), elsewhere, deleted))
			second := label("Second", others)
			var err error
			if kind == "participants" {
				err = store.Participants().Delete(t.Context(), deleted)
			} else {
				err = store.Drivers().Delete(t.Context(), deleted)
			}
			if err != nil {
				t.Fatal(err)
			}

			title := regexp.MustCompile(`class="select-row-title">([^<]*)<`)
			pages := regexp.MustCompile(`requestPlannerPicker\('` + kind + `',  (\d+) \)">(Previous|Next)`)
			picker := func(form url.Values) (names []string, links, body string) {
				t.Helper()
				w := postForm(t, "/api/v1/planner/"+kind, form, h.HandlePlannerPicker)
				if w.Code != http.StatusOK {
					t.Fatalf("%v: status=%d body=%s", form, w.Code, w.Body.String())
				}
				for _, match := range title.FindAllStringSubmatch(w.Body.String(), -1) {
					names = append(names, match[1])
				}
				for _, match := range pages.FindAllStringSubmatch(w.Body.String(), -1) {
					links += match[2] + "=" + match[1] + " "
				}
				return names, links, w.Body.String()
			}
			matchNames := func(from, to int) []string {
				names := make([]string, 0, to-from)
				for i := from; i < to; i++ {
					names = append(names, fmt.Sprintf("Match %03d", i))
				}
				return names
			}
			for _, test := range []struct {
				offset, links string
				labels, names []string
			}{
				{"0", "Next=50 ", []string{first}, matchNames(0, 50)},
				{"50", "Previous=0 Next=100 ", []string{first}, matchNames(50, 100)},
				{"100", "Previous=50 ", []string{first}, matchNames(100, 110)},
				{"999", "Previous=50 ", []string{first}, matchNames(100, 110)},
				{"-7", "Next=50 ", []string{first}, matchNames(0, 50)},
				{"100", "Previous=50 ", []string{second, first}, append(matchNames(100, 110), "Other label 0", "Other label 1", "Other label 2", "Other label 3", "Other label 4")},
				{"50", "", []string{second}, []string{"Other label 0", "Other label 1", "Other label 2", "Other label 3", "Other label 4"}},
				{"50", "", []string{"999999"}, nil},
			} {
				names, links, body := picker(url.Values{"search": {"  mApLe "}, "label_ids": test.labels, "offset": {test.offset}})
				if !slices.Equal(names, test.names) || links != test.links {
					t.Fatalf("offset=%s labels=%v: rows=%v links=%q; want rows=%v links=%q", test.offset, test.labels, names, links, test.names, test.links)
				}
				if len(test.labels) == 1 && strings.Count(body, `data-labels="`+test.labels[0]+`"`) != len(test.names) {
					t.Fatalf("offset=%s labels=%v: visible rows lost their label IDs", test.offset, test.labels)
				}
			}

			names, links, body := picker(url.Values{"select": {"all"}, "search": {"maple"}, "label_ids": {first}, "offset": {"50"}, field: {fmt.Sprint(elsewhere), fmt.Sprint(deleted)}})
			if !slices.Equal(names, matchNames(50, 100)) || links != "Previous=0 Next=100 " {
				t.Fatalf("select all page: rows=%v links=%q", names, links)
			}
			if strings.Count(body, " checked>") != 111 || strings.Count(body, `name="`+field+`"`) != 111 {
				t.Fatalf("select all with a filter must select the 110 matches and keep the earlier off-filter choice: %d checked", strings.Count(body, " checked>"))
			}
			if !strings.Contains(body, fmt.Sprintf(`name="%s" value="%d"`, field, elsewhere)) || strings.Contains(body, fmt.Sprintf(`value="%d"`, deleted)) {
				t.Fatal("hidden selection must keep live off-page people and drop deleted ones")
			}

			home := httptest.NewRecorder()
			h.HandleIndexPage(home, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
			var homeNames []string
			for _, match := range title.FindAllStringSubmatch(home.Body.String(), -1) {
				homeNames = append(homeNames, match[1])
			}
			if home.Code != http.StatusOK || !slices.Equal(homeNames, matchNames(0, 50)) || pages.FindString(home.Body.String()) == "" || strings.Count(home.Body.String(), `data-labels="`+first+`"`) != 50 {
				t.Fatalf("home picker first page: status=%d rows=%v", home.Code, homeNames)
			}
		})
	}
}

func TestLocationEditorPaginatesAndChoosesTheRequestedLocation(t *testing.T) {
	h, store := newTestPageHandler(t)
	var last int64
	for i := 1; i <= 26; i++ {
		location, err := store.ActivityLocations().Create(t.Context(), &models.ActivityLocation{Name: fmt.Sprintf("Venue %02d", i), Address: "1 Test St"})
		if err != nil {
			t.Fatal(err)
		}
		last = location.ID
	}
	const path = "/api/v1/planner/location-editor"
	for _, test := range []struct {
		query, present, absent string
	}{
		{"", "Venue 01", "Venue 26"},
		{"?offset=25", "Venue 26", "Venue 01"},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path+test.query, nil)
		req.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		h.HandleLocationEditor(w, req)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), test.present) || strings.Contains(w.Body.String(), test.absent) {
			t.Fatalf("location page %q: %d %s", test.query, w.Code, w.Body.String())
		}
	}
	w := postForm(t, path, url.Values{"location_id": {fmt.Sprint(last)}}, h.HandleLocationEditor)
	if w.Code != http.StatusOK || w.Header().Get("HX-Retarget") != "#event-activity-location-select" || !strings.Contains(w.Body.String(), "Venue 26") {
		t.Fatalf("location choice: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
}
