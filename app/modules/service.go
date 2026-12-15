package modules

// ServerOptions are the flags of "service start". An empty Listen and a zero
// Port were not given: the server then uses the saved setting, and the code
// default when nothing is saved.
type ServerOptions struct {
	Listen string
	Port   int
}

// StartServer runs the server until it stops. The workers package registers
// it at init time, so that the CLI here can start the server without an
// import cycle.
var StartServer func(opts ServerOptions) error
