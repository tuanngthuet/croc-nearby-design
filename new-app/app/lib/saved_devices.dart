import 'dart:convert';
import 'dart:io';
import 'package:flutter/material.dart';
import 'package:file_selector/file_selector.dart' as files;
import 'platform_files.dart';
import 'transfers.dart';
import 'saved_push.dart';
import 'main.dart' show formatBytes;

class SavedDevicesView extends StatefulWidget {
  const SavedDevicesView({required this.transfers, super.key});
  final Transfers transfers;
  @override
  State<SavedDevicesView> createState() => _SavedDevicesViewState();
}

class _SavedDevicesViewState extends State<SavedDevicesView> {
  bool working = false;
  Future<void> act(Future<void> Function() operation) async {
    if (working) return;
    setState(() => working = true);
    try {
      await operation();
    } on Object catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text('$e')));
      }
    } finally {
      if (mounted) setState(() => working = false);
    }
  }

  Future<String?> input(String title,
      {String value = '', bool secret = false}) async {
    final controller = TextEditingController(text: value);
    final result = await showDialog<String>(
        context: context,
        builder: (context) => AlertDialog(
                title: Text(title),
                content: TextField(
                    controller: controller,
                    autofocus: true,
                    obscureText: secret,
                    autocorrect: false,
                    enableSuggestions: !secret,
                    onSubmitted: (v) => Navigator.pop(context, v)),
                actions: [
                  TextButton(
                      onPressed: () => Navigator.pop(context),
                      child: const Text('Hủy')),
                  FilledButton(
                      onPressed: () => Navigator.pop(context, controller.text),
                      child: const Text('Lưu'))
                ]));
    await Future<void>.delayed(const Duration(milliseconds: 350));
    controller.dispose();
    return result;
  }

  Future<void> configure() async {
    if (widget.transfers.savedDevices['fcm_configured'] != true) {
      throw const FormatException(
          'Điền cấu hình FCM trong .env rồi build lại ứng dụng.');
    }
    final token = await SavedPush.token(requestPermission: true);
    if (token.isNotEmpty) {
      await widget.transfers.savedAction(
          {'operation': 'configure', 'token': token, 'platform': 'android'});
    } else {
      await widget.transfers.savedAction({'operation': 'wake'});
    }
  }

  Future<void> backup(bool restore) async {
    final password = await input(
        restore
            ? 'Mật khẩu bản sao lưu'
            : 'Mật khẩu sao lưu (ít nhất 10 ký tự)',
        secret: true);
    if (password == null) return;
    if (restore) {
      final picked = await openFiles();
      if (picked.length != 1) return;
      final raw = await File(picked.single.path).readAsBytes();
      await widget.transfers.savedAction({
        'operation': 'restore',
        'password': password,
        'data': base64Encode(raw)
      });
    } else {
      final result = await widget.transfers
          .savedAction({'operation': 'backup', 'password': password});
      final raw = base64Decode(result['data'] as String);
      if (AppPlatform.isAndroid) {
        final dir = await Directory(
                '${AppPlatform.paths!['cache']}/saved-peer-backup-${DateTime.now().millisecondsSinceEpoch}')
            .create();
        await File('${dir.path}/croc-devices.crocpeer')
            .writeAsBytes(raw, flush: true);
        await AppPlatform.openFolder(dir.path);
      } else {
        final location =
            await files.getSaveLocation(suggestedName: 'croc-devices.crocpeer');
        if (location != null) {
          await File(location.path).writeAsBytes(raw, flush: true);
        }
      }
    }
  }

  Future<void> receive(Map<String, dynamic> offer, bool accept) async {
    if (accept && !await widget.transfers.ensureReceiveDirectory()) return;
    final destination = AppPlatform.isAndroid
        ? '${widget.transfers.engineDestination}/saved-${DateTime.now().millisecondsSinceEpoch}'
        : widget.transfers.destination;
    await widget.transfers.savedAction({
      'operation': 'reply',
      'request_id': offer['request_id'],
      'accept': accept,
      if (accept) 'directory': destination
    });
  }

  @override
  Widget build(BuildContext context) {
    final state = widget.transfers.savedDevices;
    final peers = (state['peers'] as List? ?? []).cast<Map<String, dynamic>>();
    final offers =
        (state['offers'] as List? ?? []).cast<Map<String, dynamic>>();
    final jobs = (state['jobs'] as List? ?? []).cast<Map<String, dynamic>>();
    return ListView(padding: const EdgeInsets.all(24), children: [
      Text('Thiết bị đã lưu', style: Theme.of(context).textTheme.headlineSmall),
      const SizedBox(height: 8),
      const Text('Gửi bằng mã ba từ ở lần đầu để lưu và xác nhận thiết bị.'),
      if (working) const LinearProgressIndicator(),
      if (state['available'] == false)
        Text(state['error'] as String? ?? 'Kho thiết bị chưa sẵn sàng.'),
      if (state['fcm_configured'] != true)
        const Padding(
            padding: EdgeInsets.symmetric(vertical: 12),
            child: Text(
                'Chưa cấu hình FCM. Điền .env rồi build lại để gửi tới thiết bị đã lưu.')),
      if (state['fcm_configured'] == true)
        Padding(
            padding: const EdgeInsets.symmetric(vertical: 12),
            child: Text(state['fcm_registered'] == true
                ? 'FCM đã sẵn sàng trên thiết bị này.'
                : 'Đang đăng ký nhận FCM trên thiết bị này…')),
      Wrap(spacing: 8, children: [
        TextButton.icon(
            onPressed: working ? null : () => act(configure),
            icon: const Icon(Icons.cloud_outlined),
            label: const Text('FCM')),
        TextButton(
            onPressed: working ? null : () => act(() => backup(false)),
            child: const Text('Sao lưu')),
        TextButton(
            onPressed: working ? null : () => act(() => backup(true)),
            child: const Text('Khôi phục'))
      ]),
      if (state['error'] != null)
        Text(state['error'] as String,
            style: TextStyle(color: Theme.of(context).colorScheme.error)),
      if (peers.isEmpty)
        const Padding(
            padding: EdgeInsets.symmetric(vertical: 24),
            child: Text('Chưa có thiết bị đã lưu.')),
      for (final peer in peers)
        Card(
            child: Padding(
                padding: const EdgeInsets.all(12),
                child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      ListTile(
                          contentPadding: EdgeInsets.zero,
                          leading: const Icon(Icons.devices),
                          title: Text(peer['name'] as String),
                          subtitle: Text(peer['confirmed'] != true
                              ? 'Đang chờ xác nhận'
                              : peer['linked'] == true
                                  ? 'Đã lưu · có địa chỉ FCM'
                                  : 'Đã lưu · cần ghép đôi lại khi FCM sẵn sàng'),
                          trailing: IconButton(
                              tooltip: 'Xóa thiết bị',
                              icon: const Icon(Icons.delete_outline),
                              onPressed: working
                                  ? null
                                  : () => act(() async {
                                        final yes = await showDialog<bool>(
                                            context: context,
                                            builder: (c) => AlertDialog(
                                                    title: const Text(
                                                        'Xóa thiết bị?'),
                                                    content: const Text(
                                                        'Khóa cặp bị xóa ở máy này ngay. Máy kia sẽ xóa khi đồng bộ lại.'),
                                                    actions: [
                                                      TextButton(
                                                          onPressed: () =>
                                                              Navigator.pop(
                                                                  c, false),
                                                          child: const Text(
                                                              'Hủy')),
                                                      FilledButton(
                                                          onPressed: () =>
                                                              Navigator.pop(
                                                                  c, true),
                                                          child:
                                                              const Text('Xóa'))
                                                    ]));
                                        if (yes == true) {
                                          await widget.transfers.savedAction({
                                            'operation': 'forget',
                                            'peer_id': peer['device_id']
                                          });
                                        }
                                      }))),
                      const Text('Thiết bị đã ghép đôi tự động nhận tệp.'),
                      Wrap(spacing: 8, children: [
                        FilledButton.icon(
                            onPressed: working || peer['confirmed'] != true
                                ? null
                                : () => act(() async {
                                      final picked = await openFiles();
                                      if (picked.isNotEmpty) {
                                        await widget.transfers.savedAction({
                                          'operation': 'send',
                                          'peer_id': peer['device_id'],
                                          'paths':
                                              picked.map((f) => f.path).toList()
                                        });
                                      }
                                    }),
                            icon: const Icon(Icons.upload_file),
                            label: const Text('Gửi tệp')),
                        TextButton(
                            onPressed: working || peer['confirmed'] != true
                                ? null
                                : () => act(() async {
                                      final dir = await getDirectoryPath(
                                          forSending: true);
                                      if (dir != null) {
                                        await widget.transfers.savedAction({
                                          'operation': 'send',
                                          'peer_id': peer['device_id'],
                                          'paths': [dir]
                                        });
                                      }
                                    }),
                            child: const Text('Thư mục')),
                        TextButton(
                            onPressed: working || peer['confirmed'] != true
                                ? null
                                : () => act(() async {
                                      final text = await input('Văn bản gửi');
                                      if (text != null && text.isNotEmpty) {
                                        await widget.transfers.savedAction({
                                          'operation': 'send',
                                          'peer_id': peer['device_id'],
                                          'text': text
                                        });
                                      }
                                    }),
                            child: const Text('Văn bản'))
                      ]),
                    ]))),
      for (final offer in offers)
        Card(
            child: ListTile(
                title: Text('${offer['name']} muốn gửi tệp'),
                subtitle: Text(
                    '${offer['files']} tệp · ${formatBytes((offer['bytes'] as num).toInt())}'),
                trailing: Wrap(children: [
                  TextButton(
                      onPressed: working
                          ? null
                          : () => act(() => receive(offer, false)),
                      child: const Text('Từ chối')),
                  FilledButton(
                      onPressed: working
                          ? null
                          : () => act(() => receive(offer, true)),
                      child: const Text('Nhận'))
                ]))),
      for (final job in jobs.where((j) => j['incoming'] != true))
        ListTile(
            title: Text(switch (job['state']) {
              'offered' => 'Đang chờ máy nhận',
              'ready' => 'Máy nhận đã sẵn sàng',
              'starting' => 'Đang kết nối',
              'started' => 'Đang truyền',
              'completed' => 'Đã gửi xong',
              'rejected' => 'Máy nhận từ chối',
              'cancelled' => 'Đã hủy',
              'interrupted' => 'Gián đoạn — gửi lại để tạo lượt mới',
              'failed' => 'Gửi thất bại',
              _ => 'Lượt gửi không còn khả dụng'
            }),
            trailing: job['state'] == 'offered'
                ? TextButton(
                    onPressed: working
                        ? null
                        : () => act(() async {
                              await widget.transfers.savedAction({
                                'operation': 'cancel',
                                'request_id': job['request_id']
                              });
                            }),
                    child: const Text('Hủy'))
                : null),
    ]);
  }
}
