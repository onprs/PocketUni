//go:build js && wasm

package main

import (
	"syscall/js"
)

func main() {
	eng, err := newComputeEngine()
	if err != nil {
		panic(err)
	}
	js.Global().Set("pocketuniInvoke", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return string(invokeCompute(eng, nil))
		}
		return string(invokeCompute(eng, []byte(args[0].String())))
	}))
	select {}
}
