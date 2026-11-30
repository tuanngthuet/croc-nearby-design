import 'dart:convert';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'media.dart';

/// An OS IME connection. Edits, including IME composition replacements, are
/// translated to input at the remote caret, without a send/confirm dialog.
class RemoteKeyboardButton extends StatefulWidget {
  const RemoteKeyboardButton(
      {required this.media, this.light = false, super.key});
  final MediaController media;
  final bool light;
  @override
  State<RemoteKeyboardButton> createState() => _RemoteKeyboardButtonState();
}

class _RemoteKeyboardButtonState extends State<RemoteKeyboardButton> {
  static const anchor = '\u200b';
  final controller = TextEditingController(text: anchor);
  final focus = FocusNode();
  String previous = anchor;
  bool resetting = false;
  bool get allowed =>
      widget.media.controlling &&
      widget.media.controlAllowed &&
      widget.media.state == 'streaming';
  @override
  void initState() {
    super.initState();
    controller.selection = const TextSelection.collapsed(offset: 1);
    controller.addListener(edited);
    widget.media.addListener(permissionChanged);
  }

  void permissionChanged() {
    if (!allowed) {
      focus.unfocus();
      reset();
    }
  }

  void reset() {
    resetting = true;
    previous = anchor;
    controller.value = const TextEditingValue(
        text: anchor, selection: TextSelection.collapsed(offset: 1));
    resetting = false;
  }

  void edited() {
    if (resetting || controller.text == previous) return;
    if (!allowed) {
      reset();
      return;
    }
    final before = previous.replaceAll(anchor, '').characters.toList();
    final after = controller.text.replaceAll(anchor, '').characters.toList();
    int common = 0;
    while (common < before.length &&
        common < after.length &&
        before[common] == after[common]) {
      common++;
    }
    final events = <Map<String, dynamic>>[];
    final deletes = before.length -
        common +
        (previous == anchor && controller.text.isEmpty ? 1 : 0);
    for (int i = 0; i < deletes; i++) {
      events.addAll([
        {'type': 'key', 'code': 'Backspace', 'down': true},
        {'type': 'key', 'code': 'Backspace', 'down': false}
      ]);
    }
    final inserted = after.skip(common).join();
    var chunk = '';
    var bytes = 0;
    void flushText() {
      if (chunk.isNotEmpty) events.add({'type': 'text', 'text': chunk});
      chunk = '';
      bytes = 0;
    }

    for (final rune in inserted.runes) {
      if (rune == 10) {
        flushText();
        events.addAll([
          {'type': 'key', 'code': 'Enter', 'down': true},
          {'type': 'key', 'code': 'Enter', 'down': false}
        ]);
      } else {
        final character = String.fromCharCode(rune);
        final length = utf8.encode(character).length;
        if (bytes + length > 4096) flushText();
        chunk += character;
        bytes += length;
      }
    }
    flushText();
    previous = controller.text;
    // Croc bounds each batch to 64 events.
    for (int i = 0; i < events.length; i += 64) {
      if (!widget.media
          .sendInput(events.sublist(i, (i + 64).clamp(0, events.length)))) {
        break;
      }
    }
    if (controller.text.isEmpty ||
        (after.length > 1024 && controller.value.composing.isCollapsed)) {
      reset();
    }
  }

  @override
  void didUpdateWidget(RemoteKeyboardButton oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.media != widget.media) {
      oldWidget.media.removeListener(permissionChanged);
      widget.media.addListener(permissionChanged);
      focus.unfocus();
      reset();
    }
  }

  @override
  void dispose() {
    widget.media.removeListener(permissionChanged);
    controller.removeListener(edited);
    controller.dispose();
    focus.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) =>
      Row(mainAxisSize: MainAxisSize.min, children: [
        SizedBox(
            width: 1,
            height: 1,
            child: TextField(
              key: const ValueKey('remote-ime'),
              controller: controller,
              focusNode: focus,
              autocorrect: false,
              enableSuggestions: false,
              enableInteractiveSelection: false,
              keyboardType: TextInputType.multiline,
              textInputAction: TextInputAction.newline,
              maxLines: null,
              decoration: const InputDecoration(
                  border: InputBorder.none, contentPadding: EdgeInsets.zero),
              style: const TextStyle(fontSize: 1, color: Colors.transparent),
              showCursor: false,
            )),
        IconButton(
            tooltip: 'Bàn phím thiết bị',
            color: widget.light ? Colors.white : null,
            icon: const Icon(Icons.keyboard),
            onPressed: () {
              if (!allowed) return;
              if (focus.hasFocus &&
                  MediaQuery.viewInsetsOf(context).bottom > 0) {
                focus.unfocus();
              } else {
                focus.requestFocus();
                SystemChannels.textInput.invokeMethod<void>('TextInput.show');
              }
            }),
      ]);
}
