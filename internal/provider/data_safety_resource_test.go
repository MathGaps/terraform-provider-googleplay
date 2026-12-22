// Copyright (c) MathGaps
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/MathGaps/terraform-provider-googleplay/internal/fakeplay"
)

const dataSafetyHeader = "Question ID (machine readable),Response ID (machine readable),Response value," +
	"Answer requirement,Human-friendly question label\r\n"

const (
	dataSafetyNothing = dataSafetyHeader +
		"PSL_DATA_COLLECTION_COLLECTS_PERSONAL_DATA,,false,REQUIRED,Does your app collect data?\r\n"
	dataSafetyDiagnostics = dataSafetyHeader +
		"PSL_DATA_COLLECTION_COLLECTS_PERSONAL_DATA,,true,REQUIRED,Does your app collect data?\r\n" +
		"PSL_DATA_TYPES_APP_PERFORMANCE,PSL_CRASH_LOGS,,MULTIPLE_CHOICE,\"App info, and performance / Crash logs\"\r\n" +
		"PSL_DATA_TYPES_APP_PERFORMANCE,PSL_PERFORMANCE_DIAGNOSTICS,true,MULTIPLE_CHOICE,Diagnostics\r\n"
)

func dataSafetyConfig(content string) string {
	return fmt.Sprintf(`
resource "googleplay_data_safety" "test" {
  package_name  = %q
  safety_labels = %q
}`, unitPackage, content)
}

// dataSafetyIs checks that the app's form is exactly the text configured, line
// endings included.
func dataSafetyIs(fake *fakeplay.Server, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := fake.DataSafety(unitPackage); got != want {
			return fmt.Errorf("the Data safety form is %q, want %q", got, want)
		}

		return nil
	}
}

func TestDataSafetyResource_lifecycle(t *testing.T) {
	fake := newUnitFake(t)

	const name = "googleplay_data_safety.test"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		// Destroying leaves the form as it was.
		CheckDestroy: dataSafetyIs(fake, dataSafetyDiagnostics),
		Steps: []resource.TestStep{
			{
				Config: dataSafetyConfig(dataSafetyNothing),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "id", unitPackage),
					dataSafetyIs(fake, dataSafetyNothing),
				),
			},
			{
				Config: dataSafetyConfig(dataSafetyDiagnostics),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate),
				}},
				Check: dataSafetyIs(fake, dataSafetyDiagnostics),
			},
			{
				Config:   dataSafetyConfig(dataSafetyDiagnostics),
				PlanOnly: true,
			},
		},
	})

	if writes := requestsMatching(fake, `^POST [^?]*/dataSafety(\?|$)`); len(writes) != 2 {
		t.Errorf("the form was written %d times, want 2: %v", len(writes), writes)
	}
	if others := requestsMatching(fake, `/edits`); len(others) != 0 {
		t.Errorf("the form is no part of an edit, but edits were used: %v", others)
	}
}

func TestDataSafetyResource_apiError(t *testing.T) {
	fake := newUnitFake(t)
	fake.FailNext(http.MethodPost, `/dataSafety$`, http.StatusBadRequest, "INVALID_ARGUMENT")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      dataSafetyConfig(dataSafetyNothing),
			ExpectError: regexp.MustCompile(`Unable to write the Data safety form`),
		}},
	})
}

func TestDataSafetyResource_invalidCSVFailsThePlan(t *testing.T) {
	fake := newUnitFake(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      dataSafetyConfig("a,b\n1,2\n"),
			ExpectError: regexp.MustCompile(`Invalid Data safety CSV`),
		}},
	})

	if requests := fake.Requests(); len(requests) != 0 {
		t.Errorf("an invalid file reached the API: %v", requests)
	}
}

func TestCheckDataSafetyCSV(t *testing.T) {
	tests := map[string]struct {
		content string
		want    string // Part of the error, or empty for none.
	}{
		"no data collected":  {dataSafetyNothing, ""},
		"diagnostics":        {dataSafetyDiagnostics, ""},
		"unix line endings":  {strings.ReplaceAll(dataSafetyDiagnostics, "\r\n", "\n"), ""},
		"empty":              {"", "is empty"},
		"other columns":      {"Question,Response,Value\nA,B,true\n", "column 1"},
		"missing column":     {"Question ID (machine readable),Response ID (machine readable)\nA,B\n", "column 3"},
		"uneven rows":        {dataSafetyHeader + "A,B,true\n", "not valid CSV"},
		"no question id":     {dataSafetyHeader + ",B,true,REQUIRED,x\n", "row 2 has no question id"},
		"repeated response":  {dataSafetyHeader + "A,B,true,x,x\nA,B,,x,x\n", "row 3 repeats"},
		"nothing answered":   {dataSafetyHeader + "A,B,,x,x\n", "no question is answered"},
		"header and no rows": {dataSafetyHeader, "no question is answered"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			err := checkDataSafetyCSV(test.content)
			switch {
			case test.want == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)):
				t.Errorf("error is %v, want one containing %q", err, test.want)
			}
		})
	}
}
