#include "windows_input.h"

#include <cassert>
#include <cstdio>
#include <vector>

static std::vector<INPUT> g_recorded;
static void RecordSendInput(UINT count, LPINPUT inputs, int) {
  for (UINT i = 0; i < count; ++i) {
    g_recorded.push_back(inputs[i]);
  }
}

int main() {
  CrocWindowsInput input;
  input.send_fn = RecordSendInput;
  std::string error;

  // No event injection until host grants control.
  input.injectJson(R"([{"type":"key","code":"KeyA","down":true}])");
  assert(g_recorded.empty());
  assert(input.keys.empty());

  assert(input.allow(true, error));

  // Mouse move (virtual desktop), button down, modifier + key down.
  input.injectJson(
      R"([{"type":"mouseMove","x":0.25,"y":0.75},{"type":"mouseButton","button":"left","down":true},{"type":"key","code":"ControlLeft","down":true},{"type":"key","code":"KeyA","down":true}])");
  assert(input.buttons.count(1) == 1);
  assert(input.keys.count(VK_LCONTROL) == 1);
  assert(input.keys.count('A') == 1);
  assert(g_recorded.size() == 4);
  assert((g_recorded[0].mi.dwFlags & MOUSEEVENTF_VIRTUALDESK) != 0);

  // Relative motion.
  g_recorded.clear();
  input.injectJson(R"([{"type":"mouseDelta","dx":17,"dy":-13}])");
  assert(g_recorded.size() == 1);
  assert(g_recorded[0].mi.dx == 17 && g_recorded[0].mi.dy == -13);

  // releaseAll releases held keys and buttons.
  g_recorded.clear();
  input.injectJson(R"([{"type":"releaseAll"}])");
  assert(input.keys.empty());
  assert(input.buttons.empty());
  assert(g_recorded.size() == 3);

  // Unicode Vietnamese + UTF-16 surrogate pair emoji (😄 = U+1F604 -> 0xD83D 0xDE04).
  g_recorded.clear();
  input.injectJson(R"([{"type":"text","text":"Vi\u1ec7t \ud83d\ude04"}])");
  // "Việt 😄" = 7 UTF-16 code units -> 14 KEYEVENTF_UNICODE events (down+up each).
  assert(g_recorded.size() == 14);
  assert(g_recorded[10].ki.wScan == 0xD83D && (g_recorded[10].ki.dwFlags & KEYEVENTF_UNICODE) != 0);
  assert(g_recorded[12].ki.wScan == 0xDE04 && (g_recorded[12].ki.dwFlags & KEYEVENTF_UNICODE) != 0);

  // Revoking control releases held keys and ignores subsequent events.
  input.injectJson(R"([{"type":"key","code":"ShiftLeft","down":true}])");
  assert(input.keys.count(VK_LSHIFT) == 1);
  g_recorded.clear();
  assert(input.allow(false, error));
  assert(input.keys.empty());
  assert(g_recorded.size() == 1);
  assert((g_recorded[0].ki.dwFlags & KEYEVENTF_KEYUP) != 0);

  g_recorded.clear();
  input.injectJson(R"([{"type":"key","code":"KeyB","down":true}])");
  assert(g_recorded.empty());

  std::printf("CrocWindowsInput unit tests PASSED\n");
  return 0;
}
