package ghmint

issuer := "https://token.actions.githubusercontent.com"

permissions := {
	"contents": "write",
	"pull_requests": "write",
}

default allow := false

# Both the legacy and the immutable subject forms are accepted during the migration to immutable subject claims.
allow if {
	input.sub == "repo:yagihash/ghat:environment:main"
}

allow if {
	input.sub == "repo:yagihash@1553908/ghat@1138327489:environment:main"
}

allow if {
	input.sub == "repo:yagihash/ghat:ref:refs/heads/main"
}

allow if {
	input.sub == "repo:yagihash@1553908/ghat@1138327489:ref:refs/heads/main"
}

allow if {
	startswith(input.sub, "repo:yagihash/ghat:ref:refs/tags/v")
}

allow if {
	startswith(input.sub, "repo:yagihash@1553908/ghat@1138327489:ref:refs/tags/v")
}
