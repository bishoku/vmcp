package main

import "github.com/bishoku/vmcp-tools/sdk"

func main() {}

type Input struct {
	ID string `json:"id"`
}
type Account struct {
	Account string `json:"account"`
}
type Summary struct {
	Orders  int    `json:"orders"`
	Overdue int    `json:"overdue"`
	Risk    string `json:"risk,omitempty"`
}

func overview(c sdk.Context, in Input) (Summary, error) {
	var account Account
	var out Summary
	if err := c.Call("customer", in, &account); err != nil {
		return out, err
	}
	if err := c.Parallel(sdk.Request{Name: "orders", Args: account, Into: &out.Orders}, sdk.Request{Name: "payments", Args: account, Into: &out.Overdue}); err != nil {
		return out, err
	}
	if out.Overdue > 0 {
		if err := c.Call("risk", account, &out.Risk); err != nil {
			return out, err
		}
	}
	return out, nil
}

func accountLookup(c sdk.Context, in Input) (Account, error) {
	var out Account
	err := c.Call("customer", in, &out)
	return out, err
}
