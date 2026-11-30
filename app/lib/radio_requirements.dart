class RadioRequirement {
  const RadioRequirement(this.id, this.title, this.description,
      {this.action, this.actionLabel, this.blocking = true});
  final String id;
  final String title;
  final String description;
  final String? action;
  final String? actionLabel;
  final bool blocking;
}

List<RadioRequirement> radioRequirements(
    {required bool android,
    required Map<String, dynamic> native,
    String? bluetoothRadio,
    String? ble,
    String? wifiDirect,
    String? wifiDirectHost,
    String? wifiDirectName}) {
  final issues = <RadioRequirement>[];
  if (android) {
    if (native['bluetooth_permission'] == false ||
        native['wifi_permission'] == false) {
      issues.add(const RadioRequirement(
          'permissions',
          'Cấp quyền Thiết bị lân cận',
          'Croc cần quyền Bluetooth và Wi-Fi để tìm, kết nối thiết bị.',
          action: 'permissions',
          actionLabel: 'Mở quyền ứng dụng'));
    }
    if (native['bluetooth_supported'] == false) {
      issues.add(const RadioRequirement(
          'bluetooth_unsupported',
          'Không có Bluetooth LE',
          'Thiết bị này chỉ có thể tìm máy khác qua mạng nội bộ.'));
    } else if (native['bluetooth_permission'] != false &&
        native['bluetooth_enabled'] == false) {
      issues.add(const RadioRequirement('bluetooth', 'Bật Bluetooth',
          'BLE dùng để tìm thiết bị và xác nhận kết nối trước khi tạo Wi-Fi Direct.',
          action: 'bluetooth', actionLabel: 'Bật Bluetooth'));
    }
    if (native['wifi_direct_supported'] == false) {
      issues.add(const RadioRequirement(
          'p2p_unsupported',
          'Không hỗ trợ Wi-Fi Direct',
          'Bạn vẫn có thể truyền khi hai máy cùng mạng nội bộ.'));
    } else {
      if (native['wifi_enabled'] == false) {
        issues.add(const RadioRequirement('wifi', 'Bật Wi-Fi cho Wi-Fi Direct',
            'Cần bật radio Wi-Fi; không cần kết nối router hoặc Internet.',
            action: 'wifi', actionLabel: 'Mở Wi-Fi'));
      }
      if (native['location_enabled'] == false) {
        issues.add(const RadioRequirement(
            'location',
            'Bật Vị trí để tìm Wi-Fi Direct',
            'Android yêu cầu công tắc Vị trí cho việc tìm peer. Croc không đọc tọa độ GPS.',
            action: 'location',
            actionLabel: 'Mở Vị trí'));
      }
    }
  } else {
    if (wifiDirect == 'available' && wifiDirectName == 'helper_missing') {
      issues.add(const RadioRequirement(
          'p2p_name_helper',
          'Chưa có tiện ích thiết lập tên Wi-Fi Direct',
          'Cài tiện ích Croc P2P Name cho Linux để app kiểm tra và điền tên thiết bị. Android không hiện lời mời nếu tên P2P bị trống.',
          action: 'p2p_setup',
          actionLabel: 'Thiết lập',
          blocking: false));
    } else if (wifiDirect == 'available' && wifiDirectName == 'missing_name') {
      issues.add(const RadioRequirement(
          'p2p_name',
          'Tên thiết bị Wi-Fi Direct đang trống',
          'Android cần tên P2P của Linux để hiện lời mời kết nối. Thử thiết lập lại tên bằng tiện ích Croc P2P Name.',
          action: 'retry',
          actionLabel: 'Thiết lập lại'));
    }
    if (wifiDirect == 'available' && wifiDirectHost == 'missing_dhcp_server') {
      issues.add(const RadioRequirement(
          'p2p_dhcp',
          'Chưa tạo được nhóm Wi-Fi Direct',
          'Linux cần gói dnsmasq-base hoặc dnsmasq để cấp IP khi tạo nhóm. Máy vẫn có thể tham gia nhóm do Android tạo.',
          blocking: false));
    }
    if (bluetoothRadio == 'unsupported') {
      issues.add(const RadioRequirement(
          'bluetooth_unsupported',
          'Không tìm thấy adapter Bluetooth LE',
          'Linux cần adapter Bluetooth LE để tìm thiết bị. Bạn vẫn có thể dùng LAN.'));
    } else if (bluetoothRadio == 'radio_off') {
      issues.add(const RadioRequirement('bluetooth', 'Bluetooth Linux đang tắt',
          'Bật Bluetooth trong cài đặt hệ thống để tìm thiết bị qua BLE.',
          action: 'bluetooth', actionLabel: 'Mở Bluetooth'));
    } else if (bluetoothRadio == 'permission_denied' ||
        ble == 'permission_denied') {
      issues.add(const RadioRequirement(
          'bluetooth_permission',
          'Chưa có quyền Bluetooth',
          'Tài khoản hiện tại cần quyền truy cập dịch vụ BlueZ. Kiểm tra quyền dịch vụ Bluetooth của hệ thống.'));
    } else if (bluetoothRadio == 'unavailable') {
      issues.add(const RadioRequirement(
          'bluetooth_service',
          'Bluetooth LE chưa sẵn sàng',
          'Kiểm tra adapter Bluetooth và dịch vụ BlueZ trên Linux.',
          action: 'bluetooth',
          actionLabel: 'Mở Bluetooth'));
    }
    if (wifiDirect == 'unsupported') {
      issues.add(const RadioRequirement(
          'p2p_unsupported',
          'Wi-Fi Direct không được hỗ trợ trên cấu hình hiện tại',
          'NetworkManager không cung cấp thiết bị Wi-Fi P2P cho adapter hoặc driver này. Bạn vẫn có thể dùng LAN.'));
    } else if (wifiDirect == 'radio_off') {
      issues.add(const RadioRequirement('wifi', 'Wi-Fi Linux đang tắt',
          'Wi-Fi Direct cần radio Wi-Fi bật; không cần nối router.',
          action: 'wifi', actionLabel: 'Mở Wi-Fi'));
    } else if (wifiDirect == 'hardware_blocked') {
      issues.add(const RadioRequirement(
          'wifi_hardware',
          'Wi-Fi bị khóa bằng phần cứng',
          'Bật công tắc Wi-Fi hoặc phím chế độ máy bay trên máy.'));
    } else if (wifiDirect == 'unavailable') {
      issues.add(const RadioRequirement(
          'p2p_service',
          'Wi-Fi Direct chưa sẵn sàng',
          'Kiểm tra NetworkManager và adapter có hỗ trợ Wi-Fi P2P.',
          action: 'wifi',
          actionLabel: 'Mở Wi-Fi'));
    }
  }
  if (issues.isEmpty && ble == 'unavailable') {
    issues.add(const RadioRequirement('ble_service', 'BLE chưa sẵn sàng',
        'Radio đã bật nhưng dịch vụ tìm hoặc nhận kết nối BLE chưa khởi động được.',
        action: 'retry', actionLabel: 'Kiểm tra lại'));
  }
  if (issues.isEmpty && ble == 'scan_only') {
    issues.add(const RadioRequirement(
        'ble_advertising',
        'Chưa phát được tín hiệu BLE',
        'Máy này tìm được thiết bị khác, nhưng thiết bị khác chưa thể tìm thấy máy này.',
        action: 'retry',
        actionLabel: 'Thử phát lại',
        blocking: false));
  } else if (issues.isEmpty && ble == 'advertise_only') {
    issues.add(const RadioRequirement('ble_scanning', 'Bộ quét BLE đang chờ',
        'Máy khác vẫn tìm thấy thiết bị này. Bộ quét sẽ tự thử lại sau thời gian nghỉ của hệ thống.',
        blocking: false));
  }
  return issues;
}
