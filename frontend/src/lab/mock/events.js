// The Wails Vite plugin resolves "./events.js" relative to the runtime entry
// (this directory) at startup so it can patch typed events. The lab runtime is
// a browser mock with no Wails socket, so this empty module only satisfies that
// resolution. It is never imported by the app.
export {}
