module github.com/tuanngthuet/croc-nearby-design/new-app/native/bluez

go 1.27.3

require (
	github.com/godbus/dbus/v5 v5.2.4
	github.com/schollz/croc/v11 v11.0.0
	golang.org/x/sys v0.50.0
)

require golang.org/x/net v0.62.0 // indirect

replace github.com/schollz/croc/v11 => ../../croc-engine
