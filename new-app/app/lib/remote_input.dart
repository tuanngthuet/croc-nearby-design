// Input batching, normalized coordinates and release-on-blur follow AirHand's
// client input design (MIT; native/remote-control/LICENSE.airhand). Croc owns
// validation, authentication, permission and all network I/O.
import 'dart:async';
import 'dart:ui' show ViewFocusEvent, ViewFocusState;
import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'media.dart';
import 'remote_touchpad.dart';

String remotePhysicalCode(PhysicalKeyboardKey key) {
  final hid = key.usbHidUsage;
  if (hid >= 0x70004 && hid <= 0x7001d) {
    return 'Key${String.fromCharCode(65 + hid - 0x70004)}';
  }
  if (hid >= 0x7001e && hid <= 0x70026) return 'Digit${hid - 0x7001e + 1}';
  if (hid >= 0x7003a && hid <= 0x70045) return 'F${hid - 0x7003a + 1}';
  return const <int, String>{
        0x70027: 'Digit0',
        0x70028: 'Enter',
        0x70029: 'Escape',
        0x7002a: 'Backspace',
        0x7002b: 'Tab',
        0x7002c: 'Space',
        0x7002d: 'Minus',
        0x7002e: 'Equal',
        0x7002f: 'BracketLeft',
        0x70030: 'BracketRight',
        0x70031: 'Backslash',
        0x70033: 'Semicolon',
        0x70034: 'Quote',
        0x70035: 'Backquote',
        0x70036: 'Comma',
        0x70037: 'Period',
        0x70038: 'Slash',
        0x70039: 'CapsLock',
        0x70049: 'Insert',
        0x7004a: 'Home',
        0x7004b: 'PageUp',
        0x7004c: 'Delete',
        0x7004d: 'End',
        0x7004e: 'PageDown',
        0x7004f: 'ArrowRight',
        0x70050: 'ArrowLeft',
        0x70051: 'ArrowDown',
        0x70052: 'ArrowUp',
        0x70058: 'NumpadEnter',
        0x700e0: 'ControlLeft',
        0x700e1: 'ShiftLeft',
        0x700e2: 'AltLeft',
        0x700e3: 'MetaLeft',
        0x700e4: 'ControlRight',
        0x700e5: 'ShiftRight',
        0x700e6: 'AltRight',
        0x700e7: 'MetaRight',
      }[hid] ??
      '';
}

class RemoteInputSurface extends StatefulWidget {
  const RemoteInputSurface(
      {required this.media, required this.child, this.touchpad, super.key});
  final MediaController media;
  final bool? touchpad;
  final Widget child;
  @override
  State<RemoteInputSurface> createState() => _RemoteInputSurfaceState();
}

class _RemoteInputSurfaceState extends State<RemoteInputSurface>
    with WidgetsBindingObserver {
  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state != AppLifecycleState.resumed) release();
  }

  @override
  void didChangeViewFocus(ViewFocusEvent event) {
    if (event.state == ViewFocusState.unfocused) release();
  }

  double zoom = 1;
  bool get useTouchpad =>
      widget.touchpad ??
      (Theme.of(context).platform == TargetPlatform.android ||
          Theme.of(context).platform == TargetPlatform.iOS);
  late final touchpad = RemoteTouchpad(
      emit: event,
      zoom: (factor) {
        if (mounted && active) {
          setState(() => zoom = (zoom * factor).clamp(1.0, 4.0));
        }
      });
  final focus = FocusNode(debugLabel: 'remote screen');
  final fingers = <int, int>{};
  final moves = <int, Map<String, dynamic>>{};
  int buttons = 0;
  Timer? timer;
  bool get active =>
      widget.media.controlling &&
      widget.media.controlAllowed &&
      widget.media.state == 'streaming';
  void flush() {
    timer?.cancel();
    timer = null;
    if (moves.isEmpty) return;
    final events = moves.values.toList();
    moves.clear();
    if (active) widget.media.sendInput(events);
  }

  void event(Map<String, dynamic> value) {
    if (!active) return;
    flush();
    widget.media.sendInput([value]);
  }

  void move(int id, Map<String, dynamic> value) {
    if (!active) return;
    moves[id] = value;
    timer ??= Timer(const Duration(milliseconds: 8), flush);
  }

  void release() {
    timer?.cancel();
    timer = null;
    moves.clear();
    touchpad.cancel(notify: false);
    fingers.clear();
    buttons = 0;
    if (active) {
      widget.media.sendInput([
        {'type': 'releaseAll'}
      ]);
    }
  }

  Map<String, dynamic> point(PointerEvent e) {
    final box = context.findRenderObject()! as RenderBox;
    return {
      'x': (e.localPosition.dx / box.size.width).clamp(0.0, 1.0),
      'y': (e.localPosition.dy / box.size.height).clamp(0.0, 1.0)
    };
  }

  void pointer(PointerEvent e, String phase) {
    if (!active) return;
    if (useTouchpad && e.kind == PointerDeviceKind.touch) {
      switch (phase) {
        case 'down':
          touchpad.down(e);
        case 'move':
          touchpad.move(e);
        case 'up':
          touchpad.up(e);
        case 'cancel':
          touchpad.cancel();
      }
      return;
    }
    if (phase == 'down') focus.requestFocus();
    final position = point(e);
    if (e.kind == PointerDeviceKind.touch ||
        e.kind == PointerDeviceKind.stylus) {
      if (phase == 'down') {
        final used = fingers.values.toSet();
        final free =
            List.generate(10, (i) => i).where((i) => !used.contains(i));
        if (free.isEmpty) return;
        fingers[e.pointer] = free.first;
      }
      final id = fingers[e.pointer];
      if (id == null) return;
      final value = {'type': 'touch', 'id': id, 'phase': phase, ...position};
      if (phase == 'move') {
        move(id, value);
      } else {
        event(value);
      }
      if (phase == 'up' || phase == 'cancel') fingers.remove(e.pointer);
    } else {
      final value = {'type': 'mouseMove', ...position};
      if (phase == 'move' && buttons == e.buttons) {
        move(-1, value);
      } else {
        event(value);
        const mapping = {
          kPrimaryMouseButton: 'left',
          kSecondaryMouseButton: 'right',
          kMiddleMouseButton: 'middle',
          kBackMouseButton: 'back',
          kForwardMouseButton: 'forward'
        };
        for (final entry in mapping.entries) {
          if ((buttons & entry.key) != (e.buttons & entry.key)) {
            event({
              'type': 'mouseButton',
              'button': entry.value,
              'down': e.buttons & entry.key != 0
            });
          }
        }
        buttons = e.buttons;
      }
    }
  }

  @override
  void didUpdateWidget(RemoteInputSurface old) {
    super.didUpdateWidget(old);
    if (old.media != widget.media || !active) {
      timer?.cancel();
      timer = null;
      moves.clear();
      touchpad.cancel(notify: false);
      fingers.clear();
      buttons = 0;
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    release();
    focus.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Focus(
        focusNode: focus,
        onFocusChange: (hasFocus) {
          if (!hasFocus) release();
        },
        onKeyEvent: (_, e) {
          if (!active || e.logicalKey == LogicalKeyboardKey.escape) {
            return KeyEventResult.ignored;
          }
          if (e is KeyRepeatEvent) return KeyEventResult.handled;
          final code = remotePhysicalCode(e.physicalKey);
          if (code.isEmpty) return KeyEventResult.ignored;
          event({'type': 'key', 'code': code, 'down': e is KeyDownEvent});
          return KeyEventResult.handled;
        },
        child: MouseRegion(
          cursor: active ? SystemMouseCursors.precise : MouseCursor.defer,
          onHover: (e) {
            if (active) move(-1, {'type': 'mouseMove', ...point(e)});
          },
          child: Listener(
            behavior: HitTestBehavior.opaque,
            onPointerDown: (e) => pointer(e, 'down'),
            onPointerMove: (e) => pointer(e, 'move'),
            onPointerUp: (e) => pointer(e, 'up'),
            onPointerCancel: (e) {
              pointer(e, 'cancel');
              release();
            },
            onPointerSignal: (e) {
              if (active && e is PointerScrollEvent) {
                event({
                  'type': 'wheel',
                  ...point(e),
                  'dx': e.scrollDelta.dx,
                  'dy': e.scrollDelta.dy
                });
              }
            },
            child: ClipRect(
                child: Transform.scale(
                    scale: useTouchpad ? zoom : 1, child: widget.child)),
          ),
        ),
      );
}
