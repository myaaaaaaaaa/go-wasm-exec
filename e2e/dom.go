//go:build ignore

package main

import (
	"fmt"
	"syscall/js"
)

func main() {
	document := js.Global().Get("document")
	body := document.Get("body")
	el := document.Call("createElement", "div")
	el.Set("textContent", "Hello from DOM!")
	style := el.Get("style")
	style.Set("backgroundColor", "rgb(0, 128, 255)")
	style.Set("color", "rgb(255, 255, 255)")
	style.Set("height", "50%")
	body.Call("appendChild", el)
	fmt.Println(el.Get("outerHTML").String())
}
