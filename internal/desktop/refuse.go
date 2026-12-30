package desktop

// RefuseStart says why the app can't start, in Windows' own message box
// titled Model Grimoire, with Open the data folder and Close. It is shown
// before anything of the app has started, and waits for the person. On other
// systems it does nothing: the reason goes to the terminal.
func RefuseStart(lead, text, dataDir string) {
	refuseStart(lead, text, dataDir)
}
