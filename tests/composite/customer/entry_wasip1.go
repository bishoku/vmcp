package main

import "github.com/bishoku/vmcp-tools/sdk"

//go:wasmexport vmcp_tool_overview
func run() { sdk.Run(overview) }

//go:wasmexport vmcp_tool_account
func runAccount() { sdk.Run(accountLookup) }

//go:wasmexport vmcp_reset
func reset() uint32 { return sdk.Reset() }
