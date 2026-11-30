import 'dart:async';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'platform_files.dart';
import 'transfers.dart';
import 'saved_devices.dart';
import 'code_transfer_dialog.dart';
import 'main.dart' show formatBytes;

String chatDeliveryLabel(Map<String, dynamic> message) {
  return switch (message['state']) {
    'offered' =>
      message['incoming'] == true ? 'Đang tự động nhận' : 'Đang tìm thiết bị',
    'ready' || 'starting' => 'Đang kết nối',
    'started' => 'Đang truyền',
    'sent' => 'Đã gửi',
    'delivered' => 'Đã nhận',
    'received' => 'Đã nhận · Đang lưu',
    'completed' => message['incoming'] == true ? 'Đã nhận' : 'Đã gửi',
    'save_failed' => 'Chưa lưu được',
    'rejected' => 'Đã từ chối',
    'cancelled' => 'Đã hủy',
    'expired' => 'Đã hết hạn',
    'interrupted' => 'Đã gián đoạn',
    'revoked' => 'Đã ngắt kết nối thiết bị',
    'failed' => switch (message['failure_reason']) {
        'offline' => 'Không gửi được · Offline',
        'room_timeout' => 'Không gửi được · Hết thời gian chờ room',
        _ => 'Không gửi được',
      },
    _ => 'Đang chuẩn bị',
  };
}

class CrocChatView extends StatefulWidget {
  const CrocChatView(
      {required this.transfers, required this.onLegacy, super.key});
  final Transfers transfers;
  final VoidCallback onLegacy;
  @override
  State<CrocChatView> createState() => _CrocChatViewState();
}

class _CrocChatViewState extends State<CrocChatView> {
  final _composer = TextEditingController();
  final _scroll = ScrollController();
  String? _selected;
  String? _lastMessage;
  bool _working = false;
  Transfers get transfers => widget.transfers;
  List<Map<String, dynamic>> get peers =>
      (transfers.savedDevices['peers'] as List? ?? [])
          .cast<Map<String, dynamic>>();
  List<Map<String, dynamic>> get messages =>
      (transfers.savedDevices['jobs'] as List? ?? [])
          .cast<Map<String, dynamic>>();

  @override
  void dispose() {
    _composer.dispose();
    _scroll.dispose();
    super.dispose();
  }

  Future<void> _act(Future<void> Function() action) async {
    if (_working) return;
    setState(() => _working = true);
    try {
      await action();
    } on Object catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text('$e')));
      }
    } finally {
      if (mounted) setState(() => _working = false);
    }
  }

  bool _belongs(Map<String, dynamic> row, Map<String, dynamic> peer) =>
      row['peer_id'] == peer['device_id'] ||
      (peer['aliases'] as List? ?? []).contains(row['peer_id']);

  Future<void> _connect() async {
    final prior = peers.map((p) => p['device_id']).toSet();
    await showDialog<void>(
        context: context,
        builder: (_) => CrocConnectDialog(transfers: transfers));
    if (!mounted) return;
    for (final p in peers) {
      if (!prior.contains(p['device_id']) && p['confirmed'] == true) {
        setState(() => _selected = p['device_id'] as String);
        return;
      }
    }
    final linked = transfers.savedDevices['last_connected_peer_id'] as String?;
    if (linked != null && peers.any((p) => p['device_id'] == linked)) {
      setState(() => _selected = linked);
    }
  }

  Future<void> _codeTransfer(bool receive) async {
    await showDialog<void>(
        context: context,
        barrierDismissible: false,
        builder: (_) =>
            CrocCodeTransferDialog(transfers: transfers, receive: receive));
    if (!mounted || transfers.job?.peerKind != 'app_paired') return;
    final peer = transfers.savedDevices['last_connected_peer_id'] as String?;
    if (peer != null && peers.any((p) => p['device_id'] == peer)) {
      setState(() => _selected = peer);
    }
  }

  Future<void> _rename() async {
    final controller = TextEditingController(
        text:
            transfers.savedDevices['name'] as String? ?? transfers.deviceName);
    final name = await showDialog<String>(
        context: context,
        builder: (c) => AlertDialog(
              title: const Text('Tên của bạn'),
              content: TextField(
                  controller: controller,
                  autofocus: true,
                  maxLength: 48,
                  textCapitalization: TextCapitalization.words,
                  decoration: const InputDecoration(labelText: 'Tên thiết bị'),
                  onSubmitted: (v) => Navigator.pop(c, v)),
              actions: [
                TextButton(
                    onPressed: () => Navigator.pop(c),
                    child: const Text('Hủy')),
                FilledButton(
                    onPressed: () => Navigator.pop(c, controller.text),
                    child: const Text('Lưu'))
              ],
            ));
    await Future<void>.delayed(const Duration(milliseconds: 300));
    controller.dispose();
    if (name != null && name.trim().isNotEmpty) {
      await transfers.renameSaved(name.trim());
    }
  }

  Future<void> _sendText(Map<String, dynamic> peer) async {
    final text = _composer.text.trim();
    if (text.isEmpty) return;
    await transfers.savedAction(
        {'operation': 'send', 'peer_id': peer['device_id'], 'text': text});
    _composer.clear();
  }

  Future<void> _attach(Map<String, dynamic> peer, bool folder) async {
    final paths = <String>[];
    if (folder) {
      final path = await getDirectoryPath(forSending: true);
      if (path != null) paths.add(path);
    } else {
      paths.addAll((await openFiles()).map((f) => f.path));
    }
    if (paths.isNotEmpty) {
      await transfers.savedAction(
          {'operation': 'send', 'peer_id': peer['device_id'], 'paths': paths});
    }
  }

  Widget _avatar(String name, {double radius = 22}) => CircleAvatar(
      radius: radius,
      backgroundColor: const Color(0xffdce8f5),
      foregroundColor: const Color(0xff245c91),
      child: Text(name.trim().isEmpty
          ? '?'
          : String.fromCharCode(name.trim().runes.first).toUpperCase()));

  Widget _sidebar(bool wide) {
    final name =
        transfers.savedDevices['name'] as String? ?? transfers.deviceName;
    return Material(
        color: const Color(0xfffafbfd),
        child: Column(children: [
          Padding(
              padding: const EdgeInsets.fromLTRB(20, 20, 8, 14),
              child: Row(children: [
                _avatar(name),
                const SizedBox(width: 12),
                Expanded(
                    child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                      const Text('Croc Chat',
                          style: TextStyle(
                              fontSize: 22, fontWeight: FontWeight.w700)),
                      Text(name,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                              color: Theme.of(context)
                                  .colorScheme
                                  .onSurfaceVariant)),
                    ])),
                IconButton(
                    tooltip: 'Đổi tên của bạn',
                    onPressed: _working ? null : () => _act(_rename),
                    icon: const Icon(Icons.edit_outlined, size: 20)),
                PopupMenuButton<String>(
                    tooltip: 'Tùy chọn Croc Chat',
                    onSelected: (value) {
                      if (value == 'legacy') widget.onLegacy();
                      if (value == 'settings') {
                        Navigator.of(context).push(MaterialPageRoute<void>(
                            builder: (_) => Scaffold(
                                appBar: AppBar(
                                    title: const Text('Thiết bị & sao lưu')),
                                body: ListenableBuilder(
                                    listenable: transfers,
                                    builder: (context, child) =>
                                        SavedDevicesView(
                                            transfers: transfers)))));
                      }
                    },
                    itemBuilder: (_) => const [
                          PopupMenuItem(
                              value: 'legacy',
                              child: Text('Gửi / nhận bằng mã Croc gốc')),
                          PopupMenuItem(
                              value: 'settings',
                              child: Text('Thiết bị & sao lưu')),
                        ]),
              ])),
          Padding(
              padding: const EdgeInsets.fromLTRB(20, 0, 20, 10),
              child: Row(children: [
                Expanded(
                    child: OutlinedButton.icon(
                        onPressed: transfers.ready && !transfers.busy
                            ? () => _codeTransfer(true)
                            : null,
                        icon: const Icon(Icons.download_outlined),
                        label: const Text('Nhận file'))),
                const SizedBox(width: 8),
                Expanded(
                    child: OutlinedButton.icon(
                        onPressed: transfers.ready && !transfers.busy
                            ? () => _codeTransfer(false)
                            : null,
                        icon: const Icon(Icons.upload_outlined),
                        label: const Text('Gửi file'))),
              ])),
          if (transfers.busy && transfers.job?.route == 'croc_code')
            Padding(
                padding: const EdgeInsets.symmetric(horizontal: 20),
                child: TextButton.icon(
                    onPressed: () => _codeTransfer(
                        transfers.job!.direction == TransferDirection.receive),
                    icon: const Icon(Icons.swap_horiz),
                    label: const Text('Xem lượt truyền bằng mã'))),
          Padding(
              padding: const EdgeInsets.fromLTRB(20, 0, 20, 16),
              child: SizedBox(
                  width: double.infinity,
                  child: FilledButton.icon(
                      onPressed: transfers.busy ? null : _connect,
                      icon: const Icon(Icons.add_rounded),
                      label: const Text('Kết nối thiết bị')))),
          if (transfers.savedDevices['available'] == false)
            Padding(
                padding: const EdgeInsets.all(16),
                child: Text(transfers.savedDevices['error'] as String? ??
                    'Đang mở danh sách hội thoại…')),
          Expanded(
              child: peers.isEmpty
                  ? Center(
                      child: Padding(
                          padding: const EdgeInsets.all(28),
                          child:
                              Column(mainAxisSize: MainAxisSize.min, children: [
                            const Icon(Icons.forum_outlined,
                                size: 42, color: Color(0xff8ba0b4)),
                            const SizedBox(height: 16),
                            const Text('Chưa có cuộc trò chuyện',
                                style: TextStyle(fontWeight: FontWeight.w600)),
                            const SizedBox(height: 8),
                            Text(
                                'Kết nối bằng mã ba từ để bắt đầu gửi tệp và tin nhắn.',
                                textAlign: TextAlign.center,
                                style: TextStyle(
                                    color: Theme.of(context)
                                        .colorScheme
                                        .onSurfaceVariant)),
                          ])))
                  : ListView.builder(
                      itemCount: peers.length,
                      itemBuilder: (_, i) {
                        final peer = peers[i];
                        final rows =
                            messages.where((m) => _belongs(m, peer)).toList();
                        final last = rows.isEmpty ? null : rows.last;
                        final preview = last == null
                            ? 'Đã kết nối · Bắt đầu trò chuyện'
                            : last['kind'] == 'text' &&
                                    (last['text'] as String? ?? '').isNotEmpty
                                ? last['text'] as String
                                : chatDeliveryLabel(last);
                        final unread = rows
                            .where((m) =>
                                m['incoming'] == true &&
                                m['state'] == 'offered')
                            .length;
                        return Padding(
                            padding: const EdgeInsets.symmetric(
                                horizontal: 10, vertical: 3),
                            child: ListTile(
                                shape: RoundedRectangleBorder(
                                    borderRadius: BorderRadius.circular(18)),
                                selected: _selected == peer['device_id'],
                                selectedTileColor: const Color(0xffe8f0fa),
                                leading: _avatar(peer['name'] as String),
                                title: Text(peer['name'] as String,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: const TextStyle(
                                        fontWeight: FontWeight.w600)),
                                subtitle: Text(preview,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis),
                                trailing: unread == 0
                                    ? null
                                    : Badge(label: Text('$unread')),
                                onTap: () => setState(() {
                                      _selected = peer['device_id'] as String;
                                      _lastMessage = null;
                                    })));
                      })),
        ]));
  }

  Widget _message(Map<String, dynamic> row, Map<String, dynamic> peer) {
    final incoming = row['incoming'] == true;
    final text = row['text'] as String? ?? '';
    final labels = (row['labels'] as List? ?? []).cast<String>();
    final isText = row['kind'] == 'text' || text.isNotEmpty;
    final received = !incoming && row['state'] == 'completed';
    final sending = !incoming &&
        {'offered', 'ready', 'starting', 'started'}.contains(row['state']);
    final job = transfers.job;
    final active = job != null &&
        job.request['saved_request_id'] == row['request_id'] &&
        job.id == row['transfer_id'] &&
        !job.terminal;
    final timestamp = DateTime.fromMillisecondsSinceEpoch(
        (row['created_at'] as num? ?? 0).toInt());
    final time = TimeOfDay.fromDateTime(timestamp).format(context);
    return Align(
        alignment: incoming ? Alignment.centerLeft : Alignment.centerRight,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 460),
          child: Padding(
              padding: const EdgeInsets.symmetric(vertical: 6),
              child: Column(
                  crossAxisAlignment: incoming
                      ? CrossAxisAlignment.start
                      : CrossAxisAlignment.end,
                  children: [
                    Container(
                        padding: const EdgeInsets.all(16),
                        decoration: BoxDecoration(
                            color: incoming
                                ? Colors.white
                                : const Color(0xff2467cf),
                            border: incoming
                                ? Border.all(color: const Color(0xffe2e7ee))
                                : null,
                            borderRadius: BorderRadius.circular(20)),
                        child: DefaultTextStyle(
                            style: TextStyle(
                                color: incoming
                                    ? const Color(0xff243746)
                                    : Colors.white,
                                fontSize: 15),
                            child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                mainAxisSize: MainAxisSize.min,
                                children: [
                                  if (isText && text.isNotEmpty)
                                    SelectableText(text)
                                  else
                                    Row(
                                        mainAxisSize: MainAxisSize.min,
                                        children: [
                                          Icon(
                                              isText
                                                  ? Icons.chat_bubble_outline
                                                  : Icons
                                                      .insert_drive_file_outlined,
                                              color: incoming
                                                  ? const Color(0xff2467cf)
                                                  : Colors.white,
                                              size: 30),
                                          const SizedBox(width: 12),
                                          Flexible(
                                              child: Column(
                                                  crossAxisAlignment:
                                                      CrossAxisAlignment.start,
                                                  mainAxisSize:
                                                      MainAxisSize.min,
                                                  children: [
                                                Text(
                                                    isText
                                                        ? 'Tin nhắn'
                                                        : labels.isEmpty
                                                            ? '${row['files'] ?? 1} tệp'
                                                            : labels.join('\n'),
                                                    style: const TextStyle(
                                                        fontWeight:
                                                            FontWeight.w600)),
                                                if (!isText)
                                                  Text(
                                                      formatBytes((row['bytes']
                                                                  as num? ??
                                                              0)
                                                          .toInt()),
                                                      style: const TextStyle(
                                                          fontSize: 12)),
                                              ])),
                                        ]),
                                  if (active)
                                    Padding(
                                        padding: const EdgeInsets.only(top: 12),
                                        child: LinearProgressIndicator(
                                            value: job.bytesTotal > 0
                                                ? job.bytesDone / job.bytesTotal
                                                : null)),
                                  if (!incoming && row['state'] == 'failed')
                                    TextButton(
                                      onPressed: _working
                                          ? null
                                          : () => _act(() async {
                                                await transfers.savedAction({
                                                  'operation': 'retry',
                                                  'request_id':
                                                      row['request_id']
                                                });
                                              }),
                                      child: const Text('Thử lại',
                                          style:
                                              TextStyle(color: Colors.white)),
                                    ),
                                  if (row['state'] == 'save_failed')
                                    TextButton(
                                        onPressed: transfers.busy || _working
                                            ? null
                                            : () => _act(() =>
                                                transfers.retrySavedPublication(
                                                    row['request_id']
                                                        as String)),
                                        child: const Text('Thử lưu lại')),
                                  if (incoming &&
                                      row['published'] == true &&
                                      !isText &&
                                      (row['directory'] as String? ?? '')
                                          .isNotEmpty)
                                    TextButton.icon(
                                        onPressed: () => _act(() =>
                                            AppPlatform.openFolder(
                                                row['directory'] as String)),
                                        icon: const Icon(
                                            Icons.folder_open_outlined),
                                        label: const Text('Mở thư mục')),
                                ]))),
                    Padding(
                        padding: const EdgeInsets.fromLTRB(8, 5, 8, 0),
                        child: Wrap(
                            crossAxisAlignment: WrapCrossAlignment.center,
                            children: [
                              Text('$time · ${chatDeliveryLabel(row)}',
                                  style: const TextStyle(
                                      fontSize: 11, color: Color(0xff6d7e90))),
                              if (received)
                                const Padding(
                                    padding: EdgeInsets.only(left: 5),
                                    child: Icon(Icons.done_all,
                                        size: 15, color: Color(0xff2467cf))),
                              if (sending)
                                InkWell(
                                    onTap: _working
                                        ? null
                                        : () => _act(() async {
                                              await transfers.savedAction({
                                                'operation': 'cancel',
                                                'request_id': row['request_id']
                                              });
                                            }),
                                    child: const Padding(
                                        padding: EdgeInsets.only(left: 8),
                                        child: Text('Hủy',
                                            style: TextStyle(
                                                fontSize: 11,
                                                color: Color(0xff6d7e90))))),
                            ])),
                  ])),
        ));
  }

  Widget _conversation(Map<String, dynamic> peer, bool wide) {
    final rows = messages.where((m) => _belongs(m, peer)).toList();
    final latest =
        rows.isEmpty ? '' : '${peer['device_id']}:${rows.last['request_id']}';
    if (latest != _lastMessage) {
      _lastMessage = latest;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && _scroll.hasClients) {
          _scroll.animateTo(_scroll.position.maxScrollExtent,
              duration: const Duration(milliseconds: 220),
              curve: Curves.easeOut);
        }
      });
    }
    final canSend = !_working && peer['confirmed'] == true;
    return Column(children: [
      Container(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 12),
          color: Colors.white,
          child: Row(children: [
            if (!wide)
              IconButton(
                  tooltip: 'Danh sách hội thoại',
                  icon: const Icon(Icons.arrow_back),
                  onPressed: () => setState(() => _selected = null)),
            _avatar(peer['name'] as String, radius: 20),
            const SizedBox(width: 12),
            Expanded(
                child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                  Text(peer['name'] as String,
                      style: const TextStyle(
                          fontWeight: FontWeight.w700, fontSize: 17)),
                ])),
            IconButton(
                tooltip: 'Tùy chọn hội thoại',
                icon: const Icon(Icons.more_horiz),
                onPressed: () {
                  Navigator.of(context).push(MaterialPageRoute<void>(
                      builder: (_) => Scaffold(
                          appBar:
                              AppBar(title: const Text('Thiết bị & sao lưu')),
                          body: ListenableBuilder(
                              listenable: transfers,
                              builder: (context, child) =>
                                  SavedDevicesView(transfers: transfers)))));
                }),
          ])),
      Expanded(
          child: ColoredBox(
              color: const Color(0xfff2f5f9),
              child: rows.isEmpty
                  ? const Center(
                      child: Text('Gửi một tin nhắn hoặc tệp để bắt đầu.',
                          style: TextStyle(color: Color(0xff6d7e90))))
                  : ListView.builder(
                      controller: _scroll,
                      padding: const EdgeInsets.all(18),
                      itemCount: rows.length,
                      itemBuilder: (_, i) => _message(rows[i], peer)))),
      if (_working) const LinearProgressIndicator(minHeight: 2),
      if (transfers.savedDevices['error'] case final String error
          when error.isNotEmpty)
        Padding(
            padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 6),
            child: Text(error,
                style: TextStyle(
                    color: Theme.of(context).colorScheme.error, fontSize: 12))),
      SafeArea(
          top: false,
          child: Padding(
              padding: const EdgeInsets.fromLTRB(8, 10, 12, 10),
              child: Row(crossAxisAlignment: CrossAxisAlignment.end, children: [
                PopupMenuButton<bool>(
                    tooltip: 'Đính kèm',
                    enabled: canSend,
                    icon: const Icon(Icons.add_circle_outline,
                        color: Color(0xff2467cf)),
                    onSelected: (folder) => _act(() => _attach(peer, folder)),
                    itemBuilder: (_) => const [
                          PopupMenuItem(value: false, child: Text('Gửi tệp')),
                          PopupMenuItem(
                              value: true, child: Text('Gửi thư mục')),
                        ]),
                Expanded(
                    child: TextField(
                        controller: _composer,
                        minLines: 1,
                        maxLines: 5,
                        textInputAction: TextInputAction.newline,
                        decoration: InputDecoration(
                            hintText: 'Nhắn tin…',
                            filled: true,
                            fillColor: const Color(0xffedf1f7),
                            border: OutlineInputBorder(
                                borderRadius: BorderRadius.circular(24),
                                borderSide: BorderSide.none),
                            contentPadding: const EdgeInsets.symmetric(
                                horizontal: 18, vertical: 12)))),
                const SizedBox(width: 6),
                IconButton.filled(
                    tooltip: 'Gửi tin nhắn',
                    onPressed:
                        canSend ? () => _act(() => _sendText(peer)) : null,
                    icon: const Icon(Icons.arrow_upward_rounded)),
              ]))),
    ]);
  }

  @override
  Widget build(BuildContext context) => ListenableBuilder(
      listenable: transfers,
      builder: (context, child) => LayoutBuilder(builder: (context, bounds) {
            final wide = bounds.maxWidth >= 760;
            Map<String, dynamic>? selected;
            for (final p in peers) {
              if (p['device_id'] == _selected ||
                  (p['aliases'] as List? ?? []).contains(_selected)) {
                selected = p;
              }
            }
            if (!wide) {
              return selected == null
                  ? _sidebar(false)
                  : _conversation(selected, false);
            }
            return Row(children: [
              SizedBox(width: 320, child: _sidebar(true)),
              const VerticalDivider(width: 1),
              Expanded(
                  child: selected == null
                      ? ColoredBox(
                          color: const Color(0xfff2f5f9),
                          child: Center(
                              child: Column(
                                  mainAxisSize: MainAxisSize.min,
                                  children: [
                                const Icon(Icons.forum_outlined,
                                    size: 62, color: Color(0xff8ba0b4)),
                                const SizedBox(height: 20),
                                const Text(
                                    'Tệp và tin nhắn, trong một cuộc trò chuyện',
                                    style: TextStyle(
                                        fontSize: 20,
                                        fontWeight: FontWeight.w600)),
                                const SizedBox(height: 8),
                                const Text(
                                    'Chọn thiết bị ở bên trái hoặc tạo kết nối mới.',
                                    style: TextStyle(color: Color(0xff6d7e90))),
                              ])))
                      : _conversation(selected, true)),
            ]);
          }));
}

class CrocConnectDialog extends StatefulWidget {
  const CrocConnectDialog({required this.transfers, super.key});
  final Transfers transfers;
  @override
  State<CrocConnectDialog> createState() => _CrocConnectDialogState();
}

class _CrocConnectDialogState extends State<CrocConnectDialog> {
  final _code = TextEditingController();
  bool _mine = false;
  bool _starting = false;
  String? _attempt;
  String? _error;
  bool _closing = false;
  @override
  void initState() {
    super.initState();
    widget.transfers.addListener(_changed);
  }

  void _changed() {
    if (!mounted || _closing) return;
    final job = widget.transfers.job;
    if (_attempt != null &&
        job?.attemptId == _attempt &&
        job!.state == 'completed') {
      _closing = true;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) Navigator.pop(context);
      });
    }
    setState(() {});
  }

  @override
  void dispose() {
    widget.transfers.removeListener(_changed);
    _code.dispose();
    super.dispose();
  }

  Future<void> _start(String code) async {
    if (!_mine && code.trim().isEmpty) {
      setState(() => _error = 'Nhập mã ba từ của đối phương.');
      return;
    }
    setState(() {
      _starting = true;
      _error = null;
    });
    try {
      await widget.transfers.pairSaved(code);
      _attempt = widget.transfers.job?.attemptId;
    } on Object catch (e) {
      _error = '$e';
    }
    if (mounted) setState(() => _starting = false);
  }

  void _close() {
    if (_attempt != null &&
        widget.transfers.job?.attemptId == _attempt &&
        widget.transfers.busy) {
      widget.transfers.cancel();
    }
    Navigator.pop(context);
  }

  @override
  Widget build(BuildContext context) {
    final job = widget.transfers.job;
    final active =
        _attempt != null && job?.attemptId == _attempt && !job!.terminal;
    final code =
        _attempt != null && job?.attemptId == _attempt ? job?.code : null;
    final error = _error ??
        (_attempt != null && job?.attemptId == _attempt ? job?.error : null);
    return PopScope(
        canPop: !active && !_starting,
        child: AlertDialog(
          title: const Text('Kết nối thiết bị'),
          content: SizedBox(
              width: 420,
              child: Column(mainAxisSize: MainAxisSize.min, children: [
                SegmentedButton<bool>(
                    segments: const [
                      ButtonSegment(
                          value: false, label: Text('Nhập mã đối phương')),
                      ButtonSegment(value: true, label: Text('Mã của tôi'))
                    ],
                    selected: {
                      _mine
                    },
                    onSelectionChanged: active || _starting
                        ? null
                        : (v) {
                            setState(() {
                              _mine = v.single;
                              _attempt = null;
                              _error = null;
                            });
                            if (_mine) unawaited(_start(''));
                          }),
                const SizedBox(height: 24),
                if (_mine) ...[
                  const Text('Nhập mã này trên thiết bị còn lại.',
                      textAlign: TextAlign.center),
                  const SizedBox(height: 16),
                  SelectableText(
                      code ??
                          (_starting || active
                              ? 'Đang tạo mã…'
                              : 'Chưa tạo mã'),
                      textAlign: TextAlign.center,
                      style: const TextStyle(
                          fontSize: 26, fontWeight: FontWeight.w700)),
                  if (code != null)
                    TextButton.icon(
                        onPressed: () =>
                            Clipboard.setData(ClipboardData(text: code)),
                        icon: const Icon(Icons.copy_outlined),
                        label: const Text('Sao chép mã')),
                  const SizedBox(height: 8),
                  const Text('Đang chờ thiết bị khác kết nối…'),
                ] else
                  TextField(
                      controller: _code,
                      autofocus: true,
                      enabled: !active && !_starting,
                      autocorrect: false,
                      enableSuggestions: false,
                      decoration: const InputDecoration(
                          labelText: 'Mã ba từ', hintText: 'word-word-word'),
                      onChanged: (_) => setState(() {}),
                      onSubmitted: (v) {
                        if (!active && !_starting && v.trim().isNotEmpty) {
                          unawaited(_start(v));
                        }
                      }),
                if (active || _starting)
                  const Padding(
                      padding: EdgeInsets.only(top: 20),
                      child: LinearProgressIndicator()),
                if (error != null)
                  Padding(
                      padding: const EdgeInsets.only(top: 12),
                      child: Text(error,
                          style: TextStyle(
                              color: Theme.of(context).colorScheme.error))),
              ])),
          actions: [
            TextButton(onPressed: _close, child: const Text('Đóng')),
            if (!_mine)
              FilledButton(
                  onPressed: active || _starting || _code.text.trim().isEmpty
                      ? null
                      : () => _start(_code.text),
                  child: const Text('Kết nối'))
          ],
        ));
  }
}
