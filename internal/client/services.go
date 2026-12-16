// SPDX-License-Identifier: BSD-3-Clause
package client

// NetworkService is a quick-access service entry stored on the coordination
// server. It is published as <label>.<network dnsDomain> by the Hub DNS.
type NetworkService struct {
	Name         string `json:"name"`
	Label        string `json:"label"`
	TargetIP     string `json:"targetIp"`
	TargetNodeID string `json:"targetNodeId,omitempty"`
	Port         int    `json:"port,omitempty"`
	Scheme       string `json:"scheme,omitempty"`
	Domain       string `json:"domain,omitempty"`
}

type setServicesReq struct {
	Services []NetworkService `json:"services"`
}
