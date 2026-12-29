// Copyright (c) MathGaps
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"google.golang.org/api/androidpublisher/v3"
)

const contactWebsiteName = "googleplay_contact_website.test"

func contactWebsiteConfig(website string) string {
	return fmt.Sprintf(`
resource "googleplay_contact_website" "test" {
  package_name = %q
  website      = %q
}`, unitPackage, website)
}

func TestContactWebsiteResource_lifecycle(t *testing.T) {
	fake := newUnitFake(t)
	fake.RequireChangesNotSentForReview(unitPackage, true)
	initial := androidpublisher.AppDetails{
		DefaultLanguage: "en-US",
		ContactEmail:    "support@example.com",
		ContactPhone:    "+12025550123",
		ContactWebsite:  "https://example.com/old",
	}
	fake.PutDetails(unitPackage, &initial)

	const first = "https://example.com/app/"
	const second = "https://example.com/contact?app=notes"
	verify := func(website string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			got := fake.Details(unitPackage)
			if got.ContactWebsite != website {
				return fmt.Errorf("got website %q, want %q", got.ContactWebsite, website)
			}
			if got.DefaultLanguage != initial.DefaultLanguage || got.ContactPhone != initial.ContactPhone ||
				got.ContactEmail != initial.ContactEmail {
				return fmt.Errorf("other app details changed")
			}

			if n := fake.OpenEdits(unitPackage); n != 0 {
				return fmt.Errorf("%d edits left open", n)
			}

			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		CheckDestroy:             verify(second),
		Steps: []resource.TestStep{
			{
				Config: contactWebsiteConfig(first),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(contactWebsiteName, "id", unitPackage),
					resource.TestCheckResourceAttr(contactWebsiteName, "website", first),
					verify(first),
				),
			},
			importSteps(contactWebsiteName)[0],
			importSteps(contactWebsiteName)[1],
			{
				Config: contactWebsiteConfig(second),
				Check:  verify(second),
			},
			{
				PreConfig: func() { fake.PutDetails(unitPackage, &initial) },
				Config:    contactWebsiteConfig(second),
				Check:     verify(second),
			},
			{
				PreConfig: func() {
					noWebsite := initial
					noWebsite.ContactWebsite = ""
					fake.PutDetails(unitPackage, &noWebsite)
				},
				Config: contactWebsiteConfig(second),
				Check:  verify(second),
			},
		},
	})
	if writes := requestsMatching(fake, `^PATCH .*/details`); len(writes) != 4 {
		t.Errorf("got %d PATCH requests, want four: create, update and two drift repairs", len(writes))
	}
	if commits := requestsMatching(fake, `:commit\?.*changesInReviewBehavior=ERROR_IF_IN_REVIEW`); len(commits) != 8 {
		t.Errorf("expected four guarded commits and four guarded retries, got %v", commits)
	}
	if retries := requestsMatching(fake, `:commit\?.*changesNotSentForReview=true`); len(retries) != 4 {
		t.Errorf("expected four manual submission retries, got %v", retries)
	}
}

func TestContactWebsiteResource_inReview(t *testing.T) {
	fake := newUnitFake(t)
	const original = "https://example.com/old"
	fake.PutDetails(unitPackage, &androidpublisher.AppDetails{ContactWebsite: original})
	fake.FailNext(http.MethodPost, `:commit$`, http.StatusBadRequest, "CHANGES_ALREADY_IN_REVIEW")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      contactWebsiteConfig("https://example.com/new"),
			ExpectError: regexp.MustCompile("Unable to write the contact website"),
		}},
	})
	if commits := requestsMatching(fake, `:commit`); len(commits) != 1 {
		t.Errorf("expected one commit with no retry, got %v", commits)
	}
	if len(requestsMatching(fake, `:commit\?.*changesInReviewBehavior=ERROR_IF_IN_REVIEW`)) != 1 {
		t.Error("commit must preserve a review in progress")
	}
	if fake.Details(unitPackage).ContactWebsite != original {
		t.Error("a rejected commit must leave the website unchanged")
	}
	if n := fake.OpenEdits(unitPackage); n != 0 {
		t.Errorf("%d edits left open", n)
	}
}

func TestContactWebsiteResource_failedPatch(t *testing.T) {
	fake := newUnitFake(t)
	fake.FailNext(http.MethodPatch, `/details$`, http.StatusForbidden, "PERMISSION_DENIED")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      contactWebsiteConfig("https://example.com/"),
			ExpectError: regexp.MustCompile("Unable to write the contact website"),
		}},
	})
	if len(requestsMatching(fake, `:commit`)) != 0 || fake.Details(unitPackage).ContactWebsite != "" {
		t.Error("a failed patch must never commit")
	}
	if n := fake.OpenEdits(unitPackage); n != 0 {
		t.Errorf("%d edits left open", n)
	}
}

func TestContactWebsiteResource_validation(t *testing.T) {
	newUnitFake(t)
	for _, website := range []string{"", "example.com", "https:///path", "ftp://example.com", "https://user@example.com", "https://example.com/bad path"} {
		t.Run(website, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testProviderFactories,
				Steps: []resource.TestStep{{
					Config:      contactWebsiteConfig(website),
					PlanOnly:    true,
					ExpectError: regexp.MustCompile("Invalid contact website"),
				}},
			})
		})
	}
}

func TestContactWebsiteResource_invalidImport(t *testing.T) {
	newUnitFake(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:        contactWebsiteConfig("https://example.com/"),
			ResourceName:  contactWebsiteName,
			ImportState:   true,
			ImportStateId: unitPackage + "/en-US",
			ExpectError:   regexp.MustCompile("Invalid import id"),
		}},
	})
}
