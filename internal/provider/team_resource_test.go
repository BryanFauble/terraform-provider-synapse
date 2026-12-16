package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func testTeamConfig(name, extra string) string {
	return fmt.Sprintf(`
provider "synapse" {}

resource "synapse_team" "t" {
  name = %q
  %s
}
`, name, extra)
}

// coreTestCheckTeam checks fields of the team a resource manages.
func coreTestCheckTeam(fake *fakeSynapse, addr string, want map[string]interface{}) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := coreTestID(s, addr)
		if err != nil {
			return err
		}
		fake.mu.Lock()
		team, ok := fake.teams[id]
		var cp map[string]interface{}
		if ok {
			cp = copyFields(team)
		}
		fake.mu.Unlock()
		if !ok {
			return fmt.Errorf("team %s does not exist in the fake", id)
		}
		for k, v := range want {
			if got := cp[k]; got != v {
				return fmt.Errorf("team %s field %s = %v, want %v", id, k, got, v)
			}
		}
		return nil
	}
}

func TestTeamResource(t *testing.T) {
	fake := newFakeSynapse(t)
	addr := "synapse_team.t"
	sameID := statecheck.CompareValue(compare.ValuesSame())

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if len(fake.teams) > 0 {
				return fmt.Errorf("teams left after destroy: %v", fake.teams)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: testTeamConfig("Data Scientists", `description = "Analysts"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", "Data Scientists"),
					resource.TestCheckResourceAttr(addr, "description", "Analysts"),
					resource.TestCheckResourceAttr(addr, "can_public_join", "false"),
					resource.TestCheckResourceAttr(addr, "created_by", fakeUserID),
					coreTestCheckTeam(fake, addr, map[string]interface{}{"name": "Data Scientists", "canPublicJoin": false}),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameID.AddStateValue(addr, tfjsonpath.New("id"))},
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Renaming and opening the team updates it in place (PUT /team).
			{
				Config: testTeamConfig("Data Scientists (open)", `
  description     = "Analysts"
  can_public_join = true`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", "Data Scientists (open)"),
					resource.TestCheckResourceAttr(addr, "can_public_join", "true"),
					coreTestCheckTeam(fake, addr, map[string]interface{}{"name": "Data Scientists (open)", "canPublicJoin": true, "description": "Analysts"}),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameID.AddStateValue(addr, tfjsonpath.New("id"))},
			},
			// Dropping can_public_join from the config returns it to false.
			{
				Config: testTeamConfig("Data Scientists (open)", `description = "Analysts"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "can_public_join", "false"),
					coreTestCheckTeam(fake, addr, map[string]interface{}{"canPublicJoin": false}),
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestTeamResourceWithoutDescription(t *testing.T) {
	newFakeSynapse(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testTeamConfig("Bare Team", ""),
				Check:  resource.TestCheckResourceAttr("synapse_team.t", "can_public_join", "false"),
			},
			{
				ResourceName:      "synapse_team.t",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}
