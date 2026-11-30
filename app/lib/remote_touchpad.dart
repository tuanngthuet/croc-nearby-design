import 'dart:async';
import 'package:flutter/gestures.dart';

/// Recognizes touchpad gestures locally; Croc transports the resulting events.
class RemoteTouchpad {
  RemoteTouchpad({required this.emit, required this.zoom});
  final void Function(Map<String, dynamic>) emit;
  final void Function(double factor) zoom;
  final points = <int, Offset>{};
  final starts = <int, Offset>{};
  Timer? hold;
  DateTime? began;
  int count = 0;
  bool moved = false, dragging = false, pinching = false, scrolling = false;
  double initialSpan = 0, previousSpan = 0;
  Offset? previousCenter, initialCenter;

  void button(String name, bool down) =>
      emit({'type': 'mouseButton', 'button': name, 'down': down});
  Offset get center =>
      points.values.reduce((a, b) => a + b) / points.length.toDouble();
  double get span => points.length == 2
      ? (points.values.first - points.values.last).distance
      : 0;

  void down(PointerEvent e) {
    if (points.isEmpty) {
      began = DateTime.now();
      count = 0;
      moved = false;
      pinching = false;
      scrolling = false;
    }
    points[e.pointer] = e.localPosition;
    starts[e.pointer] = e.localPosition;
    count = points.length > count ? points.length : count;
    hold?.cancel();
    if (points.length == 1 && count == 1) {
      hold = Timer(const Duration(milliseconds: 450), () {
        if (points.length == 1 && !moved) {
          dragging = true;
          button('left', true);
        }
      });
    } else {
      if (dragging) {
        button('left', false);
        dragging = false;
      }
      initialCenter = previousCenter = center;
      initialSpan = previousSpan = span;
    }
  }

  void move(PointerEvent e) {
    final old = points[e.pointer];
    if (old == null) return;
    points[e.pointer] = e.localPosition;
    if ((e.localPosition - starts[e.pointer]!).distance > 8) {
      moved = true;
      hold?.cancel();
    }
    if (points.length == 1 && count == 1) {
      final delta = e.localPosition - old;
      if (delta != Offset.zero) {
        emit({'type': 'mouseDelta', 'dx': delta.dx * 2, 'dy': delta.dy * 2});
      }
    } else if (points.length == 2) {
      final now = center, distance = span;
      // Latch the gesture so a pinch never also scrolls the remote app.
      if (!pinching &&
          !scrolling &&
          (distance - initialSpan).abs() > 12 &&
          (distance - initialSpan).abs() >
              (now - initialCenter!).distance * 2) {
        pinching = true;
        moved = true;
      }
      if (pinching) {
        if (previousSpan > 0 && distance > 0) zoom(distance / previousSpan);
      } else if (scrolling ||
          (!pinching &&
              (now - initialCenter!).distance > 8 &&
              (distance - initialSpan).abs() < 12)) {
        scrolling = true;
        final delta = now - previousCenter!;
        if (delta != Offset.zero) {
          emit({'type': 'wheel', 'dx': -delta.dx * 2, 'dy': -delta.dy * 2});
        }
      }
      previousSpan = distance;
      previousCenter = now;
    }
  }

  void up(PointerEvent e) {
    if (!points.containsKey(e.pointer)) return;
    hold?.cancel();
    points.remove(e.pointer);
    starts.remove(e.pointer);
    if (points.isNotEmpty) return;
    if (dragging) {
      button('left', false);
    } else if (!moved &&
        began != null &&
        DateTime.now().difference(began!).inMilliseconds < 350 &&
        count <= 2) {
      final name = count == 2 ? 'right' : 'left';
      button(name, true);
      button(name, false);
    }
    dragging = false;
    began = null;
  }

  void cancel({bool notify = true}) {
    hold?.cancel();
    hold = null;
    if (dragging && notify) button('left', false);
    points.clear();
    starts.clear();
    dragging = false;
    began = null;
  }
}
