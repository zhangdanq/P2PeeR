package invite

type Invitation struct {
	Code     string
	NodeID   string
	Role     string
	Username string
}

func Resolve(code string) (*Invitation, bool) {
	if code == "DEV-INVITE" {
		return &Invitation{
			Code:   code,
			NodeID: "node-dev-001",
			Role:   "viewer",
		}, true
	}

	return nil, false
}
