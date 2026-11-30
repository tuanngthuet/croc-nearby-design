#pragma once
// Windows OS adapter for Croc's authenticated remote input.
// Keymap, virtual-desktop coordinate mapping and held-key release follow
// AirHand (MIT; see LICENSE.airhand). No sockets live here.

#include <windows.h>

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <map>
#include <set>
#include <string>
#include <vector>

struct CrocWindowsInput {
  bool enabled = false;
  std::set<WORD> keys;
  std::set<int> buttons;
  // Optional injection hook for unit tests without sending real OS input.
  void (*send_fn)(UINT count, LPINPUT inputs, int size) = nullptr;

  ~CrocWindowsInput() { release(); }

  bool allow(bool on, std::string& error) {
    (void)error;
    if (!on) {
      release();
      enabled = false;
      return true;
    }
    enabled = true;
    return true;
  }

  void dispatch(std::vector<INPUT>& inputs) {
    if (inputs.empty()) return;
    if (send_fn) {
      send_fn(static_cast<UINT>(inputs.size()), inputs.data(), sizeof(INPUT));
    } else {
      ::SendInput(static_cast<UINT>(inputs.size()), inputs.data(), sizeof(INPUT));
    }
  }

  void moveAbsolute(double nx, double ny) {
    nx = std::max(0.0, std::min(1.0, nx));
    ny = std::max(0.0, std::min(1.0, ny));
    INPUT in{};
    in.type = INPUT_MOUSE;
    in.mi.dx = static_cast<LONG>(std::llround(nx * 65535.0));
    in.mi.dy = static_cast<LONG>(std::llround(ny * 65535.0));
    in.mi.dwFlags = MOUSEEVENTF_MOVE | MOUSEEVENTF_ABSOLUTE | MOUSEEVENTF_VIRTUALDESK;
    std::vector<INPUT> list{in};
    dispatch(list);
  }

  void moveRelative(double dx, double dy) {
    INPUT in{};
    in.type = INPUT_MOUSE;
    in.mi.dx = static_cast<LONG>(std::llround(dx));
    in.mi.dy = static_cast<LONG>(std::llround(dy));
    in.mi.dwFlags = MOUSEEVENTF_MOVE;
    std::vector<INPUT> list{in};
    dispatch(list);
  }

  void button(int btn, bool down) {
    if (btn <= 0) return;
    if (!down && !buttons.count(btn)) return;
    if (down)
      buttons.insert(btn);
    else
      buttons.erase(btn);

    INPUT in{};
    in.type = INPUT_MOUSE;
    switch (btn) {
      case 1:
        in.mi.dwFlags = down ? MOUSEEVENTF_LEFTDOWN : MOUSEEVENTF_LEFTUP;
        break;
      case 2:
        in.mi.dwFlags = down ? MOUSEEVENTF_RIGHTDOWN : MOUSEEVENTF_RIGHTUP;
        break;
      case 3:
        in.mi.dwFlags = down ? MOUSEEVENTF_MIDDLEDOWN : MOUSEEVENTF_MIDDLEUP;
        break;
      case 4:
        in.mi.dwFlags = down ? MOUSEEVENTF_XDOWN : MOUSEEVENTF_XUP;
        in.mi.mouseData = XBUTTON1;
        break;
      case 5:
        in.mi.dwFlags = down ? MOUSEEVENTF_XDOWN : MOUSEEVENTF_XUP;
        in.mi.mouseData = XBUTTON2;
        break;
      default:
        return;
    }
    std::vector<INPUT> list{in};
    dispatch(list);
  }

  static bool isExtendedVK(WORD vk) {
    switch (vk) {
      case VK_RCONTROL:
      case VK_RMENU:
      case VK_LWIN:
      case VK_RWIN:
      case VK_INSERT:
      case VK_DELETE:
      case VK_HOME:
      case VK_END:
      case VK_PRIOR:
      case VK_NEXT:
      case VK_LEFT:
      case VK_RIGHT:
      case VK_UP:
      case VK_DOWN:
      case VK_DIVIDE:
        return true;
      default:
        return false;
    }
  }

  void key(WORD vk, bool down) {
    if (vk == 0) return;
    if (!down && !keys.count(vk)) return;
    if (down)
      keys.insert(vk);
    else
      keys.erase(vk);

    INPUT in{};
    in.type = INPUT_KEYBOARD;
    UINT sc = ::MapVirtualKeyW(vk, MAPVK_VK_TO_VSC);
    if (sc != 0) {
      in.ki.wScan = static_cast<WORD>(sc);
      in.ki.dwFlags = KEYEVENTF_SCANCODE;
      if (isExtendedVK(vk)) in.ki.dwFlags |= KEYEVENTF_EXTENDEDKEY;
    } else {
      in.ki.wVk = vk;
    }
    if (!down) in.ki.dwFlags |= KEYEVENTF_KEYUP;
    std::vector<INPUT> list{in};
    dispatch(list);
  }

  void sendUnicodeText(const std::string& utf8) {
    if (utf8.empty()) return;
    int needed = ::MultiByteToWideChar(
        CP_UTF8, 0, utf8.data(), static_cast<int>(utf8.size()), nullptr, 0);
    if (needed <= 0) return;
    std::wstring utf16(static_cast<size_t>(needed), L'\0');
    ::MultiByteToWideChar(CP_UTF8, 0, utf8.data(), static_cast<int>(utf8.size()),
                          utf16.data(), needed);
    std::vector<INPUT> inputs;
    inputs.reserve(utf16.size() * 2);
    for (wchar_t ch : utf16) {
      INPUT down{};
      down.type = INPUT_KEYBOARD;
      down.ki.wScan = static_cast<WORD>(ch);
      down.ki.dwFlags = KEYEVENTF_UNICODE;
      INPUT up = down;
      up.ki.dwFlags = KEYEVENTF_UNICODE | KEYEVENTF_KEYUP;
      inputs.push_back(down);
      inputs.push_back(up);
    }
    dispatch(inputs);
  }

  void wheel(double dx, double dy) {
    std::vector<INPUT> inputs;
    if (std::abs(dy) > 0.001) {
      INPUT in{};
      in.type = INPUT_MOUSE;
      in.mi.dwFlags = MOUSEEVENTF_WHEEL;
      LONG delta = static_cast<LONG>(std::llround(-dy * 3.0));
      if (delta == 0) delta = (dy > 0 ? -WHEEL_DELTA / 4 : WHEEL_DELTA / 4);
      in.mi.mouseData = static_cast<DWORD>(delta);
      inputs.push_back(in);
    }
    if (std::abs(dx) > 0.001) {
      INPUT in{};
      in.type = INPUT_MOUSE;
      in.mi.dwFlags = MOUSEEVENTF_HWHEEL;
      LONG delta = static_cast<LONG>(std::llround(dx * 3.0));
      if (delta == 0) delta = (dx > 0 ? WHEEL_DELTA / 4 : -WHEEL_DELTA / 4);
      in.mi.mouseData = static_cast<DWORD>(delta);
      inputs.push_back(in);
    }
    dispatch(inputs);
  }

  void release() {
    auto pressed = keys;
    for (WORD vk : pressed) key(vk, false);
    auto held = buttons;
    for (int b : held) button(b, false);
  }

  static WORD keycode(const std::string& code) {
    static const std::map<std::string, WORD> kMap = {
        {"Escape", VK_ESCAPE},
        {"Enter", VK_RETURN},
        {"NumpadEnter", VK_RETURN},
        {"Space", VK_SPACE},
        {"Backspace", VK_BACK},
        {"Tab", VK_TAB},
        {"ControlLeft", VK_LCONTROL},
        {"ControlRight", VK_RCONTROL},
        {"ShiftLeft", VK_LSHIFT},
        {"ShiftRight", VK_RSHIFT},
        {"AltLeft", VK_LMENU},
        {"AltRight", VK_RMENU},
        {"MetaLeft", VK_LWIN},
        {"MetaRight", VK_RWIN},
        {"ArrowLeft", VK_LEFT},
        {"ArrowRight", VK_RIGHT},
        {"ArrowUp", VK_UP},
        {"ArrowDown", VK_DOWN},
        {"Delete", VK_DELETE},
        {"Insert", VK_INSERT},
        {"Home", VK_HOME},
        {"End", VK_END},
        {"PageUp", VK_PRIOR},
        {"PageDown", VK_NEXT},
        {"CapsLock", VK_CAPITAL},
        {"Minus", VK_OEM_MINUS},
        {"Equal", VK_OEM_PLUS},
        {"BracketLeft", VK_OEM_4},
        {"BracketRight", VK_OEM_6},
        {"Backslash", VK_OEM_5},
        {"Semicolon", VK_OEM_1},
        {"Quote", VK_OEM_7},
        {"Backquote", VK_OEM_3},
        {"Comma", VK_OEM_COMMA},
        {"Period", VK_OEM_PERIOD},
        {"Slash", VK_OEM_2},
        {"F1", VK_F1},
        {"F2", VK_F2},
        {"F3", VK_F3},
        {"F4", VK_F4},
        {"F5", VK_F5},
        {"F6", VK_F6},
        {"F7", VK_F7},
        {"F8", VK_F8},
        {"F9", VK_F9},
        {"F10", VK_F10},
        {"F11", VK_F11},
        {"F12", VK_F12},
    };
    auto it = kMap.find(code);
    if (it != kMap.end()) return it->second;
    if (code.size() == 4 && code.compare(0, 3, "Key") == 0 &&
        code[3] >= 'A' && code[3] <= 'Z') {
      return static_cast<WORD>(code[3]);
    }
    if (code.size() == 6 && code.compare(0, 5, "Digit") == 0 &&
        code[5] >= '0' && code[5] <= '9') {
      return static_cast<WORD>(code[5]);
    }
    return 0;
  }

  static int buttonCode(const std::string& name) {
    if (name == "left") return 1;
    if (name == "right") return 2;
    if (name == "middle") return 3;
    if (name == "back") return 4;
    if (name == "forward") return 5;
    return 0;
  }

  // Minimal flat-object JSON array parser for CrocEnginePollRemoteInput output.
  void injectJson(const char* json) {
    if (!enabled || !json) return;
    const char* p = json;
    while (*p && *p != '[') ++p;
    if (*p != '[') return;
    ++p;
    while (*p) {
      while (*p && (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n' || *p == ',')) ++p;
      if (*p == ']' || !*p) break;
      if (*p != '{') break;
      ++p;
      std::map<std::string, std::string> fields;
      while (*p) {
        while (*p && (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n' || *p == ',')) ++p;
        if (*p == '}' || !*p) {
          if (*p == '}') ++p;
          break;
        }
        std::string key;
        if (!parseJsonString(p, key)) break;
        while (*p && (*p == ' ' || *p == '\t' || *p == ':')) ++p;
        std::string val;
        if (*p == '"') {
          if (!parseJsonString(p, val)) break;
        } else {
          const char* start = p;
          while (*p && *p != ',' && *p != '}' && *p != ' ' && *p != '\t' && *p != '\r' && *p != '\n') ++p;
          val.assign(start, p);
        }
        fields[key] = val;
      }
      applyEvent(fields);
    }
  }

 private:
  static bool parseJsonString(const char*& p, std::string& out) {
    if (*p != '"') return false;
    ++p;
    out.clear();
    while (*p && *p != '"') {
      if (*p == '\\') {
        ++p;
        if (!*p) return false;
        switch (*p) {
          case '"': out.push_back('"'); ++p; break;
          case '\\': out.push_back('\\'); ++p; break;
          case '/': out.push_back('/'); ++p; break;
          case 'b': out.push_back('\b'); ++p; break;
          case 'f': out.push_back('\f'); ++p; break;
          case 'n': out.push_back('\n'); ++p; break;
          case 'r': out.push_back('\r'); ++p; break;
          case 't': out.push_back('\t'); ++p; break;
          case 'u': {
            ++p;
            uint32_t cp = 0;
            if (!parseHex4(p, cp)) return false;
            if (cp >= 0xD800 && cp <= 0xDBFF && p[0] == '\\' && p[1] == 'u') {
              p += 2;
              uint32_t low = 0;
              if (parseHex4(p, low) && low >= 0xDC00 && low <= 0xDFFF) {
                cp = 0x10000 + (((cp - 0xD800) << 10) | (low - 0xDC00));
              }
            }
            appendUtf8(out, cp);
            break;
          }
          default: out.push_back(*p); ++p; break;
        }
      } else {
        out.push_back(*p++);
      }
    }
    if (*p != '"') return false;
    ++p;
    return true;
  }

  static bool parseHex4(const char*& p, uint32_t& out) {
    out = 0;
    for (int i = 0; i < 4; ++i) {
      char c = p[i];
      uint32_t v = 0;
      if (c >= '0' && c <= '9') v = static_cast<uint32_t>(c - '0');
      else if (c >= 'a' && c <= 'f') v = static_cast<uint32_t>(c - 'a' + 10);
      else if (c >= 'A' && c <= 'F') v = static_cast<uint32_t>(c - 'A' + 10);
      else return false;
      out = (out << 4) | v;
    }
    p += 4;
    return true;
  }

  static void appendUtf8(std::string& out, uint32_t cp) {
    if (cp < 0x80) {
      out.push_back(static_cast<char>(cp));
    } else if (cp < 0x800) {
      out.push_back(static_cast<char>(0xC0 | (cp >> 6)));
      out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else if (cp < 0x10000) {
      out.push_back(static_cast<char>(0xE0 | (cp >> 12)));
      out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
      out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else {
      out.push_back(static_cast<char>(0xF0 | (cp >> 18)));
      out.push_back(static_cast<char>(0x80 | ((cp >> 12) & 0x3F)));
      out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
      out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    }
  }

  static double getNum(const std::map<std::string, std::string>& m, const char* k) {
    auto it = m.find(k);
    if (it == m.end()) return 0.0;
    return std::strtod(it->second.c_str(), nullptr);
  }

  static bool getBool(const std::map<std::string, std::string>& m, const char* k) {
    auto it = m.find(k);
    return it != m.end() && it->second == "true";
  }

  static std::string getStr(const std::map<std::string, std::string>& m, const char* k) {
    auto it = m.find(k);
    return it != m.end() ? it->second : "";
  }

  void applyEvent(const std::map<std::string, std::string>& e) {
    const std::string type = getStr(e, "type");
    if (type == "releaseAll") {
      release();
    } else if (type == "mouseMove") {
      moveAbsolute(getNum(e, "x"), getNum(e, "y"));
    } else if (type == "mouseDelta") {
      moveRelative(getNum(e, "dx"), getNum(e, "dy"));
    } else if (type == "mouseButton") {
      button(buttonCode(getStr(e, "button")), getBool(e, "down"));
    } else if (type == "touch" && static_cast<int>(getNum(e, "id")) == 0) {
      moveAbsolute(getNum(e, "x"), getNum(e, "y"));
      const std::string phase = getStr(e, "phase");
      if (phase == "down") button(1, true);
      else if (phase == "up" || phase == "cancel") button(1, false);
    } else if (type == "key") {
      key(keycode(getStr(e, "code")), getBool(e, "down"));
    } else if (type == "text") {
      sendUnicodeText(getStr(e, "text"));
    } else if (type == "wheel") {
      wheel(getNum(e, "dx"), getNum(e, "dy"));
    } else if (type == "system") {
      const std::string action = getStr(e, "action");
      WORD vk = action == "back" ? VK_ESCAPE
              : action == "home" ? VK_LWIN
              : action == "volumeUp" ? VK_VOLUME_UP
              : action == "volumeDown" ? VK_VOLUME_DOWN
              : 0;
      if (vk != 0) {
        key(vk, true);
        key(vk, false);
      }
    }
  }
};
