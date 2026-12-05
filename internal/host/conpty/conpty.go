// Package conpty runs a program on a Windows pseudo console (ConPTY, Windows 10 1809 and later):
// the Windows counterpart of a Unix pty, which github.com/creack/pty does not provide there.
//
// A pseudo console sits between two pipes. What is written to the console's input pipe arrives as
// keyboard input; what the program writes to its console comes out of the output pipe as VT
// sequences, as a terminal emulator would get them from a pty master. Start creates both pipes and
// the console, and starts the program attached to it and to nothing else: none of the agent's own
// standard handles are inherited, so a console program cannot write past the pseudo console.
//
// The output pipe ends only once the console is closed, not when the program exits (the console
// host holds its end open). Whoever waits for the program calls Hangup after it has exited, and
// reads to the end.
//
// The package is empty on other systems: there, a pty is github.com/creack/pty's.
package conpty
