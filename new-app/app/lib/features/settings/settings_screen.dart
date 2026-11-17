import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/state/transfer_providers.dart';

class SettingsScreen extends ConsumerStatefulWidget {
  const SettingsScreen({super.key});

  @override
  ConsumerState<SettingsScreen> createState() => _SettingsScreenState();
}

class _SettingsScreenState extends ConsumerState<SettingsScreen> {
  final _nameCtrl = TextEditingController();
  final _saveDirCtrl = TextEditingController();
  final _relayAddrCtrl = TextEditingController();
  final _relayPortsCtrl = TextEditingController();
  final _relayPassCtrl = TextEditingController();
  bool _onlyLocal = false;
  bool _synced = false;

  @override
  void dispose() {
    _nameCtrl.dispose();
    _saveDirCtrl.dispose();
    _relayAddrCtrl.dispose();
    _relayPortsCtrl.dispose();
    _relayPassCtrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final settings = ref.watch(settingsProvider);
    if (!_synced) {
      _nameCtrl.text = settings.displayName;
      _saveDirCtrl.text = settings.defaultSaveDir;
      _relayAddrCtrl.text = settings.relayAddress;
      _relayPortsCtrl.text = settings.relayPorts;
      _relayPassCtrl.text = settings.relayPassword;
      _onlyLocal = settings.onlyLocal;
      _synced = true;
    }

    return ListView(
      padding: const EdgeInsets.all(20),
      children: [
        Text('Cài đặt chung', style: Theme.of(context).textTheme.titleMedium),
        const SizedBox(height: 12),
        TextField(
          controller: _nameCtrl,
          decoration: const InputDecoration(
            border: OutlineInputBorder(),
            labelText: 'Tên hiển thị',
          ),
        ),
        const SizedBox(height: 12),
        Row(
          children: [
            Expanded(
              child: TextField(
                controller: _saveDirCtrl,
                decoration: const InputDecoration(
                  border: OutlineInputBorder(),
                  labelText: 'Thư mục lưu mặc định',
                ),
              ),
            ),
            const SizedBox(width: 8),
            IconButton.filledTonal(
              onPressed: () async {
                final dir = await FilePicker.platform.getDirectoryPath();
                if (dir != null) {
                  setState(() => _saveDirCtrl.text = dir);
                }
              },
              icon: const Icon(Icons.folder_open),
            ),
          ],
        ),
        const SizedBox(height: 24),
        Text('Cấu hình croc Relay',
            style: Theme.of(context).textTheme.titleMedium),
        const SizedBox(height: 12),
        TextField(
          controller: _relayAddrCtrl,
          decoration: const InputDecoration(
            border: OutlineInputBorder(),
            labelText: 'Địa chỉ Relay (để trống dùng mặc định)',
            hintText: 'croc.schollz.com',
          ),
        ),
        const SizedBox(height: 12),
        TextField(
          controller: _relayPortsCtrl,
          decoration: const InputDecoration(
            border: OutlineInputBorder(),
            labelText: 'Cổng Relay (phân cách dấu phẩy)',
            hintText: '9009,9010,9011,9012,9013',
          ),
        ),
        const SizedBox(height: 12),
        TextField(
          controller: _relayPassCtrl,
          obscureText: true,
          decoration: const InputDecoration(
            border: OutlineInputBorder(),
            labelText: 'Mật khẩu Relay (tùy chọn)',
          ),
        ),
        const SizedBox(height: 8),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          value: _onlyLocal,
          onChanged: (v) => setState(() => _onlyLocal = v),
          title: const Text('Chỉ truyền nội bộ (only-local)'),
          subtitle: const Text('Không kết nối ra relay Internet'),
        ),
        const SizedBox(height: 16),
        FilledButton.icon(
          onPressed: () async {
            await ref.read(settingsProvider.notifier).update(
                  settings.copyWith(
                    displayName: _nameCtrl.text.trim(),
                    defaultSaveDir: _saveDirCtrl.text.trim(),
                    relayAddress: _relayAddrCtrl.text.trim(),
                    relayPorts: _relayPortsCtrl.text.trim(),
                    relayPassword: _relayPassCtrl.text,
                    onlyLocal: _onlyLocal,
                  ),
                );
            if (context.mounted) {
              ScaffoldMessenger.of(context).showSnackBar(
                const SnackBar(content: Text('Đã lưu cài đặt')),
              );
            }
          },
          icon: const Icon(Icons.save),
          label: const Text('Lưu cài đặt'),
        ),
      ],
    );
  }
}
