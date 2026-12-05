// Package tinybrowser drives an embedded TinyBrowser WebAssembly engine.
// RenderHTML and RenderURL create a fresh tab
// and runtime for a one-shot screenshot. RenderHTML works offline. RenderURL
// enables HTTP requests. Use Client.Open to keep a browser session alive across
// navigation, input, inspection and capture with the browser package.
//
// One-shot screenshot dimensions are in pixels and must be positive, with at most 16 million
// pixels per image. Pass a context to cancel a render or request a deadline
// earlier than the built-in 30 seconds.
package tinybrowser
