import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'core/state/transfer_providers.dart';
import 'features/code_transfer/code_transfer_screen.dart';
import 'features/history/history_screen.dart';
import 'features/nearby/nearby_screen.dart';
import 'features/settings/settings_screen.dart';
import 'features/tasks/tasks_screen.dart';

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  runApp(const ProviderScope(child: CrocNearbyApp()));
}

class CrocNearbyApp extends StatelessWidget {
  const CrocNearbyApp({super.key});

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'Croc Nearby',
      debugShowCheckedModeBanner: false,
      theme: ThemeData(
        useMaterial3: true,
        colorSchemeSeed: Colors.teal,
        brightness: Brightness.light,
      ),
      darkTheme: ThemeData(
        useMaterial3: true,
        colorSchemeSeed: Colors.teal,
        brightness: Brightness.dark,
      ),
      home: const AppShell(),
    );
  }
}

class AppShell extends ConsumerStatefulWidget {
  const AppShell({super.key});

  @override
  ConsumerState<AppShell> createState() => _AppShellState();
}

class _AppShellState extends ConsumerState<AppShell> {
  int _selectedIndex = 0;

  static const _destinations = [
    NavigationDestination(
      icon: Icon(Icons.radar_outlined),
      selectedIcon: Icon(Icons.radar),
      label: 'Thiết bị gần',
    ),
    NavigationDestination(
      icon: Icon(Icons.qr_code_2_outlined),
      selectedIcon: Icon(Icons.qr_code_2),
      label: 'Gửi/Nhận mã',
    ),
    NavigationDestination(
      icon: Icon(Icons.sync_alt_outlined),
      selectedIcon: Icon(Icons.sync_alt),
      label: 'Tác vụ',
    ),
    NavigationDestination(
      icon: Icon(Icons.history_outlined),
      selectedIcon: Icon(Icons.history),
      label: 'Lịch sử',
    ),
    NavigationDestination(
      icon: Icon(Icons.settings_outlined),
      selectedIcon: Icon(Icons.settings),
      label: 'Cài đặt',
    ),
  ];

  @override
  Widget build(BuildContext context) {
    final coreInit = ref.watch(coreInitProvider);
    final isWide = MediaQuery.sizeOf(context).width >= 720;

    final body = switch (_selectedIndex) {
      0 => const NearbyScreen(),
      1 => const CodeTransferScreen(),
      2 => const TasksScreen(),
      3 => const HistoryScreen(),
      _ => const SettingsScreen(),
    };

    return Scaffold(
      appBar: AppBar(
        title: const Text('Croc Nearby'),
        actions: [
          coreInit.when(
            data: (_) => const Padding(
              padding: EdgeInsets.only(right: 12),
              child: Chip(
                avatar: Icon(Icons.check_circle, size: 16, color: Colors.green),
                label: Text('Core sẵn sàng'),
              ),
            ),
            loading: () => const Padding(
              padding: EdgeInsets.only(right: 12),
              child: SizedBox(
                width: 18,
                height: 18,
                child: CircularProgressIndicator(strokeWidth: 2),
              ),
            ),
            error: (err, _) => Padding(
              padding: const EdgeInsets.only(right: 12),
              child: Tooltip(
                message: err.toString(),
                child: const Chip(
                  avatar: Icon(Icons.warning_amber, size: 16, color: Colors.orange),
                  label: Text('Thiếu thư viện core'),
                ),
              ),
            ),
          ),
        ],
      ),
      body: Column(
        children: [
          if (coreInit.hasError)
            MaterialBanner(
              content: Text(
                'Không nạp được thư viện Go core (core.dll / libcore.so): ${coreInit.error}',
              ),
              actions: [
                TextButton(
                  onPressed: () => ref.invalidate(coreInitProvider),
                  child: const Text('Thử lại'),
                ),
              ],
            ),
          Expanded(
            child: isWide
                ? Row(
                    children: [
                      NavigationRail(
                        selectedIndex: _selectedIndex,
                        onDestinationSelected: (i) =>
                            setState(() => _selectedIndex = i),
                        labelType: NavigationRailLabelType.all,
                        destinations: _destinations
                            .map((d) => NavigationRailDestination(
                                  icon: d.icon,
                                  selectedIcon: d.selectedIcon,
                                  label: Text(d.label),
                                ))
                            .toList(),
                      ),
                      const VerticalDivider(width: 1),
                      Expanded(child: body),
                    ],
                  )
                : body,
          ),
        ],
      ),
      bottomNavigationBar: isWide
          ? null
          : NavigationBar(
              selectedIndex: _selectedIndex,
              onDestinationSelected: (i) =>
                  setState(() => _selectedIndex = i),
              destinations: _destinations,
            ),
    );
  }
}
