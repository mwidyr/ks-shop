package telegram

import "testing"

func TestCurrentMilestone(t *testing.T) {
	cases := []struct{ total, start, interval, want int }{
		{29, 30, 10, 0}, {30, 30, 10, 30}, {38, 30, 10, 30}, {53, 30, 10, 50}, {105, 30, 10, 100}, {118, 30, 10, 110}, {160, 30, 10, 160}, {1000, 30, 10, 1000},
		{249, 250, 50, 0}, {290, 250, 50, 250}, {355, 250, 50, 350},
		{95, 100, 50, 0}, {155, 100, 50, 150},
		{40, 0, 10, 0},
	}
	for _, c := range cases {
		if got := CurrentMilestone(c.total, c.start, c.interval); got != c.want {
			t.Errorf("CurrentMilestone(%d,%d,%d) = %d, want %d", c.total, c.start, c.interval, got, c.want)
		}
	}
}

func TestRepeatCountAndEffect(t *testing.T) {
	for m, want := range map[int]int{30: 3, 40: 4, 50: 5, 90: 9, 100: 10, 110: 10, 200: 10} {
		if got := RepeatCount(m); got != want {
			t.Errorf("RepeatCount(%d) = %d, want %d", m, got, want)
		}
	}
	if got := CelebrationEffect("🔥", 80); got != "🔥🔥🔥🔥🔥🔥🔥🔥" {
		t.Errorf("effect 80 = %q", got)
	}
	if got := CelebrationEffect("🔥", 250); got != "🔥🔥🔥🔥🔥🔥🔥🔥🔥🔥" {
		t.Errorf("effect 250 = %q", got)
	}
}

func TestRenderMatchesLegacyMessage(t *testing.T) {
	cfg := DefaultConfig().HostMilestone
	cfg.Template = "{celebration_effect}\n{host_name}\nTEMBUS {milestone} PCS!\n{celebration_effect}"
	got := Render(cfg.Template, Vars(TypeHostMilestone, cfg, "rere ", "Ohlala", 50, 53, 0, 0, "2026-10-11"))
	want := "🔥🔥🔥🔥🔥\nRERE\nTEMBUS 50 PCS!\n🔥🔥🔥🔥🔥"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
	// unknown variables stay visible; non-host types get no celebration effect
	if Render("{nope} {celebration_effect}|", Vars(TypeLocationMilestone, cfg, "", "A", 300, 312, 0, 0, "d")) != "{nope} |" {
		t.Error("unknown/celebration handling wrong")
	}
}

func TestNormalizeFillsDefaults(t *testing.T) {
	c := Config{}.Normalize()
	if c.HostMilestone.StartMilestone != 30 || c.LocationMilestone.StartMilestone != 250 || c.GlobalHost.Interval != 50 || c.PersonalBest.MinQty != 30 || c.HostMilestone.Template == "" {
		t.Errorf("defaults not applied: %+v", c)
	}
}

func TestEncryptRoundTrip(t *testing.T) {
	s := &Store{Secret: "k"}
	enc, err := s.encrypt("123:ABC")
	if err != nil {
		t.Fatal(err)
	}
	if enc == "123:ABC" {
		t.Fatal("token stored in plain text")
	}
	if dec, err := s.decrypt(enc); err != nil || dec != "123:ABC" {
		t.Errorf("round trip: %q %v", dec, err)
	}
	if _, err := (&Store{Secret: "other"}).decrypt(enc); err == nil {
		t.Error("wrong key must not decrypt")
	}
}

func TestDefaultConfigIsSafe(t *testing.T) {
	c := DefaultConfig().Normalize()
	if c.WorkerEnabled || c.SendEnabled {
		t.Fatalf("worker and send must default to off: %+v", c)
	}
}

func TestLogOnlyDispatchDoesNotRepeat(t *testing.T) {
	n := NewNotifier(nil, nil) // log-only never touches the DB or the network
	cfg := DefaultConfig()
	args := func() {
		n.dispatch(nil, cfg, "tok", TypeHostMilestone, "1", "2026-10-11", 30, nil, nil, 31, nil, "-1", "hi", 3, "k")
	}
	args()
	args()
	if len(n.logged) != 1 {
		t.Fatalf("expected one logged key, got %d", len(n.logged))
	}
}

func TestGMVMilestoneRules(t *testing.T) {
	rows := DefaultGMVMilestones()
	if len(rows) != 19 || rows[0] != (GMVMilestone{3000, 1}) || rows[9] != (GMVMilestone{25000, 10}) || rows[18] != (GMVMilestone{80000, 10}) {
		t.Fatalf("default table wrong: %+v", rows)
	}
	for gmv, want := range map[float64]int{2999: 0, 3000: 3000, 4999.9: 3000, 7000: 5000, 25000: 25000, 79999: 70000, 500000: 80000} {
		m, ok := CurrentGMVMilestone(gmv, rows)
		if (want == 0) == ok || m.Threshold != want {
			t.Errorf("gmv %v -> %+v ok=%v, want %d", gmv, m, ok, want)
		}
	}
	if FormatThousands(25000) != "25.000" || FormatThousands(1000000) != "1.000.000" || FormatThousands(999) != "999" || FormatThousands(0) != "0" {
		t.Error("FormatThousands")
	}
}

func TestGMVMessageMatchesSpec(t *testing.T) {
	cfg := DefaultConfig().HostGMV
	got := Render(cfg.Template, GMVVars(cfg, "rere", "Loc", GMVMilestone{25000, 3}, 102, 25480.4, 1000000, "d"))
	want := "🔥🔥🔥\nRERE TEMBUS 102 PCS!\nGMV TEMBUS NT$25.000!\nTOTAL BONUS HARI INI: Rp1.000.000\n🔥🔥🔥"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestGMVMilestoneNormalize(t *testing.T) {
	if len(Config{}.Normalize().HostGMV.Milestones) != 19 {
		t.Error("a never-saved table should get the defaults")
	}
	c := Config{HostGMV: NotificationConfig{Milestones: []GMVMilestone{{5000, 0}, {3000, 99}, {0, 4}, {5000, 2}}}}.Normalize()
	if len(c.HostGMV.Milestones) != 2 || c.HostGMV.Milestones[0] != (GMVMilestone{3000, MaxCelebrationCount}) || c.HostGMV.Milestones[1] != (GMVMilestone{5000, 2}) {
		t.Errorf("clean/dedupe/clamp/sort: %+v", c.HostGMV.Milestones)
	}
	if e := (Config{HostGMV: NotificationConfig{Milestones: []GMVMilestone{}}}).Normalize(); e.HostGMV.Milestones == nil || len(e.HostGMV.Milestones) != 0 {
		t.Error("an emptied table must stay empty")
	}
}
