import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:path/path.dart' as p;

import '../../core/models/transfer_models.dart';
import '../../core/state/transfer_providers.dart';

class NearbyScreen extends ConsumerStatefulWidget {
  const NearbyScreen({super.key});

  @override
  ConsumerState<NearbyScreen> createState() => _NearbyScreenState();
}

class _NearbyScreenState extends ConsumerState<NearbyScreen> {
  final List<String> _selectedPaths = [];

  Future<void> _pickFiles() async {
    final result = await FilePicker.platform.pickFiles(allowMultiple: true);
    if (result == null) return;
    setState(() {
      for (final path in result.paths.whereType<String>()) {
        if (!_selectedPaths.contains(path)) {
          _selectedPaths.add(path);
        }
      }
    });
  }

  Future<void> _pickFolder() async {
    final dir = await FilePicker.platform.getDirectoryPath();
    if (dir == null) return;
    setState(() {
      if (!_selectedPaths.contains(dir)) {
        _selectedPaths.add(dir);
      }
    });
  }

  void _showCapabilitiesDialog(
    BuildContext context,
    List<RuntimeCapability> caps,
  ) {
    showDialog<void>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Ma trận Capability Runtime'),
        content: SizedBox(
          width: 420,
          child: caps.isEmpty
              ? const Text('Bật tìm kiếm thiết bị gần để đọc trạng thái phần cứng.')
              : ListView.separated(
                  shrinkWrap: true,
                  itemCount: caps.length,
                  separatorBuilder: (_, __) => const Divider(height: 1),
                  itemBuilder: (context, index) {
                    final c = caps[index];
                    final ok = c.status == 'available';
                    return ListTile(
                      dense: true,
                      leading: Icon(
                        ok ? Icons.check_circle : Icons.info_outline,
                        color: ok ? Colors.green : Colors.orange,
                      ),
                      title: Text(c.name),
                      subtitle: Text(
                        c.reason != null && c.reason!.isNotEmpty
                            ? '${c.status} (${c.reason})'
                            : c.status,
                      ),
                    );
                  },
                ),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(),
            child: const Text('Đóng'),
          ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final discState = ref.watch(nearbyDiscoveryProvider);
    final settings = ref.watch(settingsProvider);
    final transferState = ref.watch(transferControllerProvider);
    final busy = transferState.activeTask != null &&
        !transferState.activeTask!.state.isTerminal;

    final policyLabel = settings.onlyLocal
        ? 'Offline-only: LAN trực tiếp → Bluetooth Classic'
        : 'Mặc định: LAN trực tiếp → croc relay → Bluetooth Classic';

    return ListView(
      padding: const EdgeInsets.all(20),
      children: [
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    const Icon(Icons.radar_rounded),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            'Chia sẻ thiết bị gần (Nearby)',
                            style: Theme.of(context).textTheme.titleMedium,
                          ),
                          Text(
                            'Tên hiển thị: ${settings.displayName}',
                            style: Theme.of(context).textTheme.bodySmall,
                          ),
                        ],
                      ),
                    ),
                    IconButton(
                      tooltip: 'Xem Capabilities',
                      icon: const Icon(Icons.tune),
                      onPressed: () => _showCapabilitiesDialog(
                        context,
                        discState.capabilities,
                      ),
                    ),
                    Switch(
                      value: discState.running,
                      onChanged: (v) {
                        final notifier =
                            ref.read(nearbyDiscoveryProvider.notifier);
                        if (v) {
                          notifier.start();
                        } else {
                          notifier.stop();
                        }
                      },
                    ),
                  ],
                ),
                const SizedBox(height: 8),
                Chip(
                  avatar: const Icon(Icons.alt_route, size: 16),
                  label: Text(policyLabel),
                ),
                if (discState.error != null) ...[
                  const SizedBox(height: 8),
                  Text(
                    discState.error!,
                    style:
                        TextStyle(color: Theme.of(context).colorScheme.error),
                  ),
                ],
              ],
            ),
          ),
        ),
        const SizedBox(height: 12),
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  '1. Chọn nội dung cần gửi',
                  style: Theme.of(context).textTheme.titleSmall,
                ),
                const SizedBox(height: 10),
                Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  children: [
                    FilledButton.tonalIcon(
                      onPressed: busy ? null : _pickFiles,
                      icon: const Icon(Icons.attach_file),
                      label: const Text('Chọn tệp'),
                    ),
                    FilledButton.tonalIcon(
                      onPressed: busy ? null : _pickFolder,
                      icon: const Icon(Icons.folder_open),
                      label: const Text('Chọn thư mục'),
                    ),
                    if (_selectedPaths.isNotEmpty)
                      TextButton.icon(
                        onPressed: busy
                            ? null
                            : () => setState(() => _selectedPaths.clear()),
                        icon: const Icon(Icons.clear_all),
                        label: const Text('Xóa'),
                      ),
                  ],
                ),
                const SizedBox(height: 8),
                if (_selectedPaths.isEmpty)
                  const Text('Chưa chọn tệp hoặc thư mục nào.')
                else
                  ..._selectedPaths.map(
                    (path) => ListTile(
                      dense: true,
                      contentPadding: EdgeInsets.zero,
                      leading: const Icon(Icons.insert_drive_file_outlined),
                      title: Text(p.basename(path)),
                      subtitle: Text(
                        path,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                  ),
              ],
            ),
          ),
        ),
        const SizedBox(height: 12),
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Text(
                      '2. Thiết bị xung quanh (${discState.peers.length})',
                      style: Theme.of(context).textTheme.titleSmall,
                    ),
                    const Spacer(),
                    if (discState.running)
                      IconButton(
                        tooltip: 'Làm mới',
                        icon: const Icon(Icons.refresh),
                        onPressed: () => ref
                            .read(nearbyDiscoveryProvider.notifier)
                            .refreshPeers(),
                      ),
                  ],
                ),
                const SizedBox(height: 8),
                if (!discState.running)
                  const Text(
                    'Bật công tắc phía trên để quét và quảng bá thiết bị gần qua UDP LAN & BLE.',
                  )
                else if (discState.peers.isEmpty)
                  const Padding(
                    padding: EdgeInsets.symmetric(vertical: 16),
                    child: Center(
                      child: Text(
                        'Đang tìm thiết bị xung quanh... Hãy mở ứng dụng ở thiết bị nhận.',
                      ),
                    ),
                  )
                else
                  ...discState.peers.map(
                    (peer) => ListTile(
                      contentPadding: EdgeInsets.zero,
                      leading: CircleAvatar(
                        child: Icon(
                          peer.verified
                              ? Icons.verified_user
                              : Icons.devices_other,
                        ),
                      ),
                      title: Text(peer.displayName),
                      subtitle: Text(
                        '${peer.verified ? "Đã xác minh" : "Chưa xác minh"} • Nguồn: ${peer.sources.join(", ").toUpperCase()}${peer.lanAddr != null ? " (${peer.lanAddr})" : ""}',
                      ),
                      trailing: FilledButton.icon(
                        onPressed: busy || _selectedPaths.isEmpty
                            ? null
                            : () => ref
                                .read(transferControllerProvider.notifier)
                                .sendToNearbyPeer(
                                  peer,
                                  List.of(_selectedPaths),
                                ),
                        icon: const Icon(Icons.send_rounded, size: 18),
                        label: const Text('Gửi'),
                      ),
                    ),
                  ),
              ],
            ),
          ),
        ),
      ],
    );
  }
}
