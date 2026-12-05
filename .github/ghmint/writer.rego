package ghmint

issuer := "https://token.actions.githubusercontent.com"

permissions := {
	"contents": "write",
	"pull_requests": "write",
}

default allow := false

allow if {
	input.sub == "repo:yagihash@1553908/ghat@1138327489:environment:main"
}

allow if {
	input.sub == "repo:yagihash@1553908/ghat@1138327489:ref:refs/heads/main"
}

allow if {
	startswith(input.sub, "repo:yagihash@1553908/ghat@1138327489:ref:refs/tags/v")
}
