package events

var (
	SignUp = Def{
		Name: "sign_up", Set: "product", Question: "Adoption",
		IDs:    []string{"user_id"},
		Fields: []Field{{Name: "method", Kind: KindString}},
	}
	SignIn = Def{
		Name: "sign_in", Set: "product", Question: "Adoption",
		IDs:    []string{"user_id"},
		Fields: []Field{{Name: "method", Kind: KindString}},
	}
	RunStarted = Def{
		Name: "run_started", Set: "product", Question: "Usage",
		IDs:    []string{"project_id"},
		Fields: []Field{{Name: "run_id", Kind: KindID}, {Name: "origin", Kind: KindString}},
	}
	RunEnded = Def{
		Name: "run_ended", Set: "product", Question: "Usage",
		IDs:    []string{"project_id"},
		Fields: []Field{{Name: "run_id", Kind: KindID}, {Name: "duration_seconds", Kind: KindFloat}},
	}
	TurnEnded = Def{
		Name: "turn_ended", Set: "financial", Question: "Spend",
		IDs: []string{"project_id"},
		Fields: []Field{
			{Name: "run_id", Kind: KindID}, {Name: "provider", Kind: KindString}, {Name: "model", Kind: KindString},
			{Name: "input_tokens", Kind: KindInt}, {Name: "output_tokens", Kind: KindInt}, {Name: "status", Kind: KindString},
		},
	}
	StorageMetered = Def{
		Name: "storage_metered", Set: "financial", Question: "Spend",
		IDs: []string{"project_id"},
		Fields: []Field{
			{Name: "seconds", Kind: KindFloat}, {Name: "micro_credits", Kind: KindInt},
		},
	}
	CreditsSpent = Def{
		Name: "credits_spent", Set: "financial", Question: "Spend",
		IDs: []string{"project_id"},
		Fields: []Field{
			{Name: "kind", Kind: KindString}, {Name: "provider", Kind: KindString},
			{Name: "model", Kind: KindString}, {Name: "micro_credits", Kind: KindInt},
		},
	}
)

var testDefs = []Def{SignUp, SignIn, RunStarted, RunEnded, TurnEnded, StorageMetered, CreditsSpent}
