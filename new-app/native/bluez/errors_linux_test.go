package bluez

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

func TestBluetoothPermissionErrorsRetainTheirCause(t *testing.T) {
	for _, cause := range []error{
		unix.EACCES, unix.EPERM,
		dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"},
		&dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"},
	} {
		original := fmt.Errorf("operation failed: %w", cause)
		result := classifyBluetoothError(original)
		if !errors.Is(result, ErrPermissionDenied) {
			t.Fatalf("permission failure lost its classification: %v", result)
		}
		if !errors.Is(result, original) {
			t.Fatal("permission failure lost its original cause")
		}
		var code interface{ BluetoothErrorCode() string }
		if !errors.As(result, &code) || code.BluetoothErrorCode() != "permission_denied" {
			t.Fatalf("permission failure has no engine error code: %v", result)
		}
		if classifyBluetoothError(result) != result {
			t.Fatal("classifying twice added another error wrapper")
		}
	}
	for _, cause := range []error{
		nil, context.Canceled, ErrRadioOff,
		dbus.Error{Name: "org.bluez.Error.InProgress"},
		dbus.Error{Name: "org.bluez.Error.NotAuthorized"},
	} {
		if result := classifyBluetoothError(cause); !reflect.DeepEqual(result, cause) {
			t.Fatalf("unrelated failure changed classification: %v", result)
		}
	}
}

func TestDBusErrorMatchesValueAndPointer(t *testing.T) {
	const name = "org.bluez.Error.InProgress"
	for _, cause := range []error{dbus.Error{Name: name}, &dbus.Error{Name: name}} {
		if !isDBusError(fmt.Errorf("wrapped: %w", cause), name) {
			t.Fatalf("D-Bus error was not recognized: %T", cause)
		}
	}
}
