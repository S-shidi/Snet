package protocol

// ACLGroup is a named group of network members used by access policies.
type ACLGroup struct {
	ID          string `json:"id"`
	NetworkID   string `json:"networkId"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
}

// ACLPolicy allows or denies communication between source and destination
// groups. Group ID "all" matches every node in the network.
type ACLPolicy struct {
	ID                  string   `json:"id"`
	NetworkID           string   `json:"networkId"`
	Name                string   `json:"name"`
	Enabled             bool     `json:"enabled"`
	Action              string   `json:"action"` // allow | deny
	SourceGroupIDs      []string `json:"sourceGroupIds"`
	DestinationGroupIDs []string `json:"destinationGroupIds"`
	CreatedAt           int64    `json:"createdAt"`
	UpdatedAt           int64    `json:"updatedAt"`
}

type ACLState struct {
	Mode     string      `json:"mode"` // open | restricted
	Version  int64       `json:"version"`
	Groups   []ACLGroup  `json:"groups"`
	Policies []ACLPolicy `json:"policies"`
}

type CreateACLGroupReq struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type UpdateACLGroupReq struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
}

type SetNodeGroupsReq struct {
	GroupIDs []string `json:"groupIds"`
}

// SetACLGroupMembersReq atomically replaces the member set of one ACL group.
type SetACLGroupMembersReq struct {
	NodeIDs []string `json:"nodeIds"`
}

type CreateACLPolicyReq struct {
	Name                string   `json:"name"`
	Enabled             *bool    `json:"enabled,omitempty"`
	Action              string   `json:"action"`
	SourceGroupIDs      []string `json:"sourceGroupIds"`
	DestinationGroupIDs []string `json:"destinationGroupIds"`
}

type UpdateACLPolicyReq struct {
	Name                *string  `json:"name,omitempty"`
	Enabled             *bool    `json:"enabled,omitempty"`
	Action              *string  `json:"action,omitempty"`
	SourceGroupIDs      []string `json:"sourceGroupIds,omitempty"`
	DestinationGroupIDs []string `json:"destinationGroupIds,omitempty"`
}

type SetACLModeReq struct {
	Mode string `json:"mode"`
}
