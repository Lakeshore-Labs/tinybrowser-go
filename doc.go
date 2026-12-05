// Package tinyshot renders HTML documents and trusted URLs to PNG with an
// embedded TinyBrowser WebAssembly component. Each call creates a fresh tab
// and runtime. RenderHTML works offline. RenderURL enables HTTP requests.
//
// Dimensions are in pixels and must be positive, with at most 16 million
// pixels per image. Pass a context to cancel a render or request a deadline
// earlier than the built-in 30 seconds.
package tinyshot
