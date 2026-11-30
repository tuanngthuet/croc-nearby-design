import 'dart:io';
import 'dart:ui';
import 'package:desktop_drop/desktop_drop.dart';
import 'package:flutter/material.dart';
import 'platform_files.dart';
import 'transfers.dart';

class CrocDropView extends StatefulWidget {
  const CrocDropView(
      {required this.transfers,
      required this.onSend,
      required this.onConnect,
      required this.onRetryDiscovery,
      super.key});
  final Transfers transfers;
  final void Function(List<String>, String, String, bool) onSend;
  final void Function(String, NearbyConnectionMethod) onConnect;
  final VoidCallback onRetryDiscovery;
  @override
  State<CrocDropView> createState() => _CrocDropViewState();
}

class _CrocDropViewState extends State<CrocDropView> {
  List<String> _paths = const [];
  String _text = '';
  bool _dragging = false;
  String? _connectionId;
  Transfers get transfers => widget.transfers;
  bool get _canChoose =>
      transfers.ready &&
      transfers.connection != null &&
      !transfers.busy &&
      !transfers.peerBusy;
  bool get _hasContent => _paths.isNotEmpty || _text.isNotEmpty;

  @override
  void initState() {
    super.initState();
    _connectionId = transfers.connection?['id'] as String?;
  }

  @override
  void didUpdateWidget(covariant CrocDropView oldWidget) {
    super.didUpdateWidget(oldWidget);
    final id = transfers.connection?['id'] as String?;
    if (_connectionId != id) {
      _connectionId = id;
      _paths = const [];
      _text = '';
    }
  }

  void _error(Object error) {
    if (mounted) {
      ScaffoldMessenger.of(context)
          .showSnackBar(SnackBar(content: Text(error.toString())));
    }
  }

  void _choose(List<String> paths, {String text = ''}) {
    if (!_canChoose) return;
    setState(() {
      _paths = paths;
      _text = text;
    });
  }

  Future<void> _pickFiles() async {
    try {
      final files = await openFiles();
      if (mounted && files.isNotEmpty) {
        _choose(files.map((f) => f.path).toList());
      }
    } on Object catch (error) {
      _error(error);
    }
  }

  Future<void> _pickDirectory() async {
    try {
      final path = await getDirectoryPath(forSending: true);
      if (mounted && path != null) _choose([path]);
    } on Object catch (error) {
      _error(error);
    }
  }

  Future<void> _compose() async {
    final text = await showDialog<String>(
        context: context,
        builder: (_) => const ShareTextDialog(actionLabel: 'Chọn văn bản'));
    if (mounted && text != null && text.isNotEmpty) {
      _choose(const [], text: text);
    }
  }

  void _send() {
    if (!_canChoose || !_hasContent) return;
    widget.onSend(
        _paths, _text, transfers.connection!['peer_token'] as String, false);
  }

  @override
  Widget build(BuildContext context) {
    final connected = transfers.connection;
    return DecoratedBox(
        decoration: const BoxDecoration(
            gradient: LinearGradient(
          begin: Alignment.topLeft,
          end: Alignment.bottomRight,
          colors: [Color(0xffe8f0f7), Color(0xfff1f0f5), Color(0xfff8f2e9)],
        )),
        child: LayoutBuilder(
            builder: (context, bounds) => SingleChildScrollView(
                  padding: EdgeInsets.all(bounds.maxWidth < 760 ? 20 : 40),
                  child: Center(
                      child: ConstrainedBox(
                    constraints: const BoxConstraints(maxWidth: 760),
                    child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          Row(children: [
                            const Expanded(
                                child: Text('CrocDrop',
                                    style: TextStyle(
                                        fontSize: 34,
                                        fontWeight: FontWeight.w600,
                                        letterSpacing: -1.3))),
                            if (connected != null)
                              TextButton.icon(
                                  onPressed: transfers.busy
                                      ? null
                                      : () {
                                          try {
                                            transfers.disconnectNearby();
                                          } on Object catch (error) {
                                            _error(error);
                                          }
                                        },
                                  icon: const Icon(Icons.link_off_rounded),
                                  label: const Text('Ngắt kết nối'))
                            else
                              IconButton(
                                  tooltip: 'Tìm lại thiết bị',
                                  onPressed: !transfers.ready ||
                                          transfers.nearbyChanging ||
                                          transfers.discoveryRefreshing ||
                                          transfers.busy
                                      ? null
                                      : widget.onRetryDiscovery,
                                  icon: transfers.discoveryRefreshing
                                      ? const SizedBox(
                                          width: 20,
                                          height: 20,
                                          child: CircularProgressIndicator(
                                              strokeWidth: 2))
                                      : const Icon(Icons.refresh_rounded)),
                          ]),
                          const SizedBox(height: 8),
                          Text(transfers.deviceName,
                              style: const TextStyle(color: Color(0xff63717e))),
                          const SizedBox(height: 28),
                          if (connected == null)
                            _devices()
                          else
                            _composer(connected),
                        ]),
                  )),
                )));
  }

  Widget _devices() =>
      Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        const Text('Kết nối thiết bị',
            style: TextStyle(fontSize: 26, fontWeight: FontWeight.w600)),
        const SizedBox(height: 8),
        const Text('Chọn thiết bị rồi nhập mã ba từ để kết nối.',
            style: TextStyle(color: Color(0xff63717e))),
        const SizedBox(height: 24),
        if (transfers.connecting) ...[
          const LinearProgressIndicator(),
          const SizedBox(height: 12),
          Text(transfers.job?.state == 'awaiting_acceptance'
              ? 'Đang chờ thiết bị kia xác nhận…'
              : transfers.job?.route == 'wifi_direct'
                  ? 'Đang tạo kết nối Wi-Fi Direct…'
                  : 'Đang thiết lập kết nối…'),
          if (transfers.job?.route == 'wifi_direct')
            const Text(
                'Cho phép lời mời Wi-Fi Direct trên hộp thoại hệ thống nếu được hỏi.'),
          Align(
              alignment: Alignment.centerLeft,
              child: TextButton(
                  onPressed: transfers.cancel,
                  child: const Text('Hủy kết nối'))),
        ] else if (transfers.job?.request['connection'] == true &&
            transfers.job?.error != null) ...[
          Text('Chưa kết nối được: ${transfers.job!.error}'),
          const SizedBox(height: 16),
        ],
        if (transfers.discoveryError != null)
          Padding(
            padding: const EdgeInsets.only(bottom: 12),
            child: Text(
                'Không thể tìm thiết bị trong LAN: ${transfers.discoveryError}',
                style: TextStyle(color: Theme.of(context).colorScheme.error)),
          ),
        _deviceSection(NearbyConnectionMethod.lan),
        const SizedBox(height: 28),
        _deviceSection(NearbyConnectionMethod.bleWiFiDirect),
      ]);

  Widget _deviceSection(NearbyConnectionMethod method) {
    final lan = method == NearbyConnectionMethod.lan;
    final peers = transfers.peers
        .where((peer) => peer.link.contains(lan ? 'LAN' : 'BLE'))
        .toList();
    final issues = transfers.missingRadioRequirements;
    return SpatialSurface(
        child: Padding(
            padding: const EdgeInsets.all(20),
            child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Row(children: [
                    Icon(lan ? Icons.lan_outlined : Icons.bluetooth_rounded,
                        color: const Color(0xff3e5e78)),
                    const SizedBox(width: 10),
                    Expanded(
                        child: Text(
                            lan ? 'Kết nối qua LAN' : 'BLE → Wi-Fi Direct',
                            style: const TextStyle(
                                fontSize: 20, fontWeight: FontWeight.w600))),
                  ]),
                  const SizedBox(height: 8),
                  Text(
                      lan
                          ? 'Hai thiết bị cùng mạng Wi-Fi hoặc Ethernet.'
                          : 'Tìm và xác nhận qua BLE, truyền qua Wi-Fi Direct. Không cần router hoặc Internet.',
                      style: const TextStyle(color: Color(0xff63717e))),
                  const SizedBox(height: 16),
                  Text(lan ? 'Thiết bị trong LAN' : 'Thiết bị tìm thấy qua BLE',
                      style: const TextStyle(fontWeight: FontWeight.w600)),
                  if (peers.isEmpty)
                    Padding(
                        padding: const EdgeInsets.symmetric(vertical: 20),
                        child: Text(
                            lan
                                ? 'Chưa tìm thấy thiết bị trong LAN. Mở CrocDrop trên máy cùng mạng.'
                                : 'Chưa tìm thấy thiết bị qua BLE. Mở CrocDrop trên thiết bị ở gần.',
                            style: const TextStyle(color: Color(0xff63717e)))),
                  for (final peer in peers)
                    ListTile(
                        key: ValueKey('${method.name}:${peer.token}'),
                        contentPadding: EdgeInsets.zero,
                        leading: const Icon(Icons.devices_rounded,
                            color: Color(0xff3e5e78)),
                        title: Text(peer.name.isEmpty
                            ? 'Thiết bị chưa xác minh'
                            : peer.name),
                        subtitle: Text(lan
                            ? 'Kết nối qua LAN'
                            : transfers.peerWiFiDirectSupport[peer.token] ==
                                    false
                                ? 'Thiết bị kia không quảng bá hỗ trợ Wi-Fi Direct'
                                : 'Kết nối qua BLE → Wi-Fi Direct'),
                        trailing: const Icon(Icons.arrow_forward_rounded),
                        enabled: transfers.ready &&
                            transfers.nearbyActive &&
                            !transfers.busy &&
                            (lan ||
                                (transfers.bleWiFiDirectReady &&
                                    transfers.peerWiFiDirectSupport[
                                            peer.token] !=
                                        false)),
                        onTap: () => widget.onConnect(peer.token, method)),
                  if (!lan) ...[
                    const Divider(height: 32),
                    Text(
                        issues.isEmpty
                            ? 'Điều kiện kết nối'
                            : 'Điều kiện còn thiếu',
                        style: const TextStyle(fontWeight: FontWeight.w600)),
                    if (issues.isEmpty)
                      Padding(
                          padding: const EdgeInsets.only(top: 8),
                          child: Text(
                              transfers.bleWiFiDirectReady
                                  ? 'Đã sẵn sàng: Bluetooth và Wi-Fi Direct đang bật, quyền truy cập đã đủ.'
                                  : 'Đang kiểm tra và khởi tạo Bluetooth, Wi-Fi Direct…',
                              style:
                                  const TextStyle(color: Color(0xff63717e)))),
                    for (final issue in issues) ...[
                      const SizedBox(height: 16),
                      Text(issue.title,
                          style: const TextStyle(fontWeight: FontWeight.w600)),
                      const SizedBox(height: 4),
                      Text(issue.description,
                          style: const TextStyle(color: Color(0xff63717e))),
                      if (issue.action != null)
                        Align(
                            alignment: Alignment.centerLeft,
                            child: TextButton(
                                onPressed: transfers.busy
                                    ? null
                                    : () async {
                                        try {
                                          await transfers
                                              .resolveRadioRequirement(
                                                  issue.action!);
                                        } on Object catch (error) {
                                          _error(error);
                                        }
                                      },
                                child: Text(issue.actionLabel!))),
                    ],
                  ],
                ])));
  }

  Widget _composer(Map<String, dynamic> connection) =>
      Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Row(children: [
          const Icon(Icons.check_circle_rounded,
              size: 18, color: Color(0xff258374)),
          const SizedBox(width: 8),
          Expanded(
              child: Text('Đã kết nối với ${connection['name']}',
                  style: const TextStyle(fontWeight: FontWeight.w600))),
        ]),
        const SizedBox(height: 8),
        Text(
            connection['route'] == 'wifi_direct'
                ? 'Wi-Fi Direct'
                : 'Mạng nội bộ',
            style: const TextStyle(color: Color(0xff63717e))),
        const SizedBox(height: 24),
        DropTarget(
          onDragEntered: (_) {
            if (_canChoose) setState(() => _dragging = true);
          },
          onDragExited: (_) => setState(() => _dragging = false),
          onDragDone: (details) {
            setState(() => _dragging = false);
            if (details.files.isNotEmpty) {
              _choose(details.files.map((f) => f.path).toList());
            }
          },
          child: SpatialSurface(
              highlight: _dragging,
              child: Padding(
                  padding: const EdgeInsets.all(28),
                  child: Column(children: [
                    Icon(
                        _dragging
                            ? Icons.file_download_outlined
                            : Icons.upload_file_rounded,
                        size: 64,
                        color: const Color(0xff496781)),
                    const SizedBox(height: 20),
                    Text(_dragging ? 'Thả tệp vào đây' : 'Chọn nội dung để gửi',
                        textAlign: TextAlign.center,
                        style: const TextStyle(
                            fontSize: 26, fontWeight: FontWeight.w600)),
                    const SizedBox(height: 10),
                    const Text('Hai thiết bị đều có thể chọn và gửi nội dung.',
                        textAlign: TextAlign.center,
                        style: TextStyle(color: Color(0xff63717e))),
                    const SizedBox(height: 24),
                    Wrap(
                        alignment: WrapAlignment.center,
                        spacing: 10,
                        runSpacing: 10,
                        children: [
                          FilledButton.icon(
                              onPressed: _canChoose ? _pickFiles : null,
                              icon: const Icon(Icons.add_rounded),
                              label: const Text('Chọn tệp')),
                          OutlinedButton.icon(
                              onPressed: _canChoose ? _pickDirectory : null,
                              icon: const Icon(Icons.folder_outlined),
                              label: const Text('Thư mục')),
                          OutlinedButton.icon(
                              onPressed: _canChoose ? _compose : null,
                              icon: const Icon(Icons.notes_rounded),
                              label: const Text('Văn bản')),
                        ]),
                    if (_hasContent) ...[
                      const SizedBox(height: 24),
                      if (_text.isNotEmpty)
                        Text(_text,
                            maxLines: 4, overflow: TextOverflow.ellipsis),
                      for (final path in _paths.take(8))
                        ListTile(
                            dense: true,
                            leading: const Icon(Icons.file_present_outlined),
                            title: Text(
                                File(path).uri.pathSegments.lastWhere(
                                    (s) => s.isNotEmpty,
                                    orElse: () => path),
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis)),
                      if (_paths.length > 8)
                        Text('Và ${_paths.length - 8} mục khác'),
                      const SizedBox(height: 16),
                      FilledButton.icon(
                          onPressed: _canChoose ? _send : null,
                          icon: const Icon(Icons.send_rounded),
                          label: const Text('Gửi nội dung')),
                      TextButton(
                          onPressed: _canChoose
                              ? () => setState(() {
                                    _paths = const [];
                                    _text = '';
                                  })
                              : null,
                          child: const Text('Bỏ chọn')),
                    ],
                  ]))),
        ),
      ]);
}

class SpatialSurface extends StatefulWidget {
  const SpatialSurface(
      {required this.child, this.highlight = false, super.key});
  final Widget child;
  final bool highlight;

  @override
  State<SpatialSurface> createState() => _SpatialSurfaceState();
}

class _SpatialSurfaceState extends State<SpatialSurface> {
  bool _hover = false;
  Offset _pointer = Offset.zero;

  @override
  Widget build(BuildContext context) {
    final reduced = MediaQuery.disableAnimationsOf(context);
    final active = _hover || widget.highlight;
    return MouseRegion(
      onEnter: (_) => setState(() => _hover = true),
      onExit: (_) => setState(() {
        _hover = false;
        _pointer = Offset.zero;
      }),
      onHover: (event) {
        final size = context.size;
        if (size == null || size.isEmpty) return;
        setState(() => _pointer = Offset(
              (event.localPosition.dx / size.width * 2 - 1).clamp(-1.0, 1.0),
              (event.localPosition.dy / size.height * 2 - 1).clamp(-1.0, 1.0),
            ));
      },
      child: AnimatedContainer(
        duration: reduced ? Duration.zero : const Duration(milliseconds: 180),
        curve: Curves.easeOutCubic,
        transform: Matrix4.translationValues(reduced ? 0 : _pointer.dx * 2,
            reduced ? 0 : _pointer.dy * 2 - (active ? 3 : 0), 0),
        decoration:
            BoxDecoration(borderRadius: BorderRadius.circular(26), boxShadow: [
          BoxShadow(
              color:
                  const Color(0xff425d76).withValues(alpha: active ? .14 : .06),
              blurRadius: active ? 32 : 20,
              offset: Offset(0, active ? 16 : 8)),
        ]),
        child: ClipRRect(
            borderRadius: BorderRadius.circular(26),
            child: BackdropFilter(
              filter: ImageFilter.blur(sigmaX: 16, sigmaY: 16),
              child: DecoratedBox(
                  decoration: BoxDecoration(
                    borderRadius: BorderRadius.circular(26),
                    border: Border.all(
                        color: widget.highlight
                            ? const Color(0xff6b96b7)
                            : Colors.white.withValues(alpha: active ? .95 : .7),
                        width: widget.highlight ? 1.5 : 1),
                    gradient: RadialGradient(
                        center: Alignment(_pointer.dx, _pointer.dy),
                        radius: 1.5,
                        colors: [
                          Colors.white.withValues(alpha: active ? .88 : .7),
                          Colors.white.withValues(alpha: .36)
                        ]),
                  ),
                  child: widget.child),
            )),
      ),
    );
  }
}

class ShareTextDialog extends StatefulWidget {
  const ShareTextDialog(
      {this.title = 'Chia sẻ văn bản',
      this.actionLabel = 'Chọn thiết bị',
      super.key});
  final String title;
  final String actionLabel;

  @override
  State<ShareTextDialog> createState() => _ShareTextDialogState();
}

class _ShareTextDialogState extends State<ShareTextDialog> {
  final _controller = TextEditingController();

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
        title: Text(widget.title),
        content: TextField(
            controller: _controller,
            autofocus: true,
            minLines: 4,
            maxLines: 8,
            decoration: const InputDecoration(hintText: 'Nhập văn bản')),
        actions: [
          TextButton(
              onPressed: () => Navigator.pop(context),
              child: const Text('Hủy')),
          FilledButton(
              onPressed: () => Navigator.pop(context, _controller.text),
              child: Text(widget.actionLabel)),
        ],
      );
}
