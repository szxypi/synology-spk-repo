package config

import (
	"testing"
)

func TestPolicyInheritanceAndPassword(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	hash, err := HashPassword("s3cretPass!")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !VerifyPassword("s3cretPass!", hash) {
		t.Fatalf("VerifyPassword failed for valid password")
	}
	if VerifyPassword("wrong", hash) {
		t.Fatalf("VerifyPassword succeeded for wrong password")
	}

	falseVal := false
	err = st.UpdateConfig(func(cfg *AppConfig) error {
		cfg.GlobalComposePolicy = SchedulePolicy{Enabled: true, Frequency: "monthly", TimeOfDay: "03:00", MonthDays: []int{1}}
		cfg.Groups = []CustomGroup{
			{
				ID:   "g1",
				Name: "核心网络",
				Policy: SchedulePolicy{
					Enabled:   true,
					Frequency: "weekly",
					TimeOfDay: "04:00",
					Weekdays:  []int{0},
				},
				Members: []string{"compose:subconverter-extended", "compose:mosdns"},
			},
		}
		cfg.Targets["compose:mosdns"] = &TargetConfig{
			Key:     "compose:mosdns",
			GroupID: "g1",
			OverridePolicy: &SchedulePolicy{
				Enabled:     true,
				Frequency:   "daily",
				TimeOfDay:   "02:30",
				UseSynoStop: &falseVal,
			},
		}
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}

	cfg := st.GetConfig()

	// Target override wins over group
	effMosdns := ResolveEffectivePolicy(&cfg, "compose:mosdns")
	if effMosdns.Source != "target" || effMosdns.Policy.Frequency != "daily" || effMosdns.UseSynoStop != false {
		t.Fatalf("unexpected mosdns policy: %+v", effMosdns)
	}

	// Group policy wins over global compose
	effSub := ResolveEffectivePolicy(&cfg, "compose:subconverter-extended")
	if effSub.Source != "group:核心网络" || effSub.Policy.Frequency != "weekly" || effSub.UseSynoStop != true {
		t.Fatalf("unexpected subconverter policy: %+v", effSub)
	}

	// Global compose fallback
	effOther := ResolveEffectivePolicy(&cfg, "compose:karakeep")
	if effOther.Source != "global_compose" || effOther.Policy.Frequency != "monthly" {
		t.Fatalf("unexpected karakeep policy: %+v", effOther)
	}
}
