#include "linux_input.h"
#include <cassert>

static void inject(CrocLinuxInput& input, const char* json) {
  g_autoptr(FlJsonMessageCodec) codec = fl_json_message_codec_new();
  g_autoptr(GBytes) bytes = g_bytes_new(json, strlen(json));
  g_autoptr(GError) error = nullptr;
  g_autoptr(FlValue) events = fl_message_codec_decode_message(FL_MESSAGE_CODEC(codec), bytes, &error);
  assert(events && !error);
  input.inject(events);
  if (input.display) XSync(input.display, False);
}
static bool held(Display* display, int code) {
  char keys[32]; XQueryKeymap(display, keys);
  int xcode=code+8;
  return (keys[xcode/8] & (1 << (xcode%8))) != 0;
}
int main(int argc, char** argv) {
  gtk_init(&argc, &argv);
  CrocLinuxInput input;
  std::string error;
  // No event injection until the host grants control.
  inject(input, R"([{"type":"key","code":"KeyA","down":true}])");
  assert(input.keys.empty());
  assert(input.allow(true,error));
  inject(input, R"([{"type":"mouseMove","x":0.25,"y":0.75},{"type":"mouseButton","button":"left","down":true},{"type":"key","code":"ControlLeft","down":true},{"type":"key","code":"KeyA","down":true}])");
  assert(held(input.display,KEY_A) && held(input.display,KEY_LEFTCTRL));
  Window root, child; int rx,ry,wx,wy; unsigned mask;
  XQueryPointer(input.display,DefaultRootWindow(input.display),&root,&child,&rx,&ry,&wx,&wy,&mask);
  assert(mask&Button1Mask);
  assert(rx==int(.25*(input.width-1)) && ry==int(.75*(input.height-1)));
  const int beforeX=rx,beforeY=ry;
  inject(input,R"([{"type":"mouseDelta","dx":17,"dy":-13}])");
  XQueryPointer(input.display,DefaultRootWindow(input.display),&root,&child,&rx,&ry,&wx,&wy,&mask);
  assert(rx==beforeX+17 && ry==beforeY-13);
  inject(input, R"([{"type":"releaseAll"}])");
  assert(!held(input.display,KEY_A) && !held(input.display,KEY_LEFTCTRL));
  assert(input.buttons.empty());
  inject(input, R"([{"type":"key","code":"ShiftLeft","down":true}])");
  assert(held(input.display,KEY_LEFTSHIFT));
  assert(input.allow(false,error));
  XSync(input.display,False);
  assert(!held(input.display,KEY_LEFTSHIFT));
  inject(input,R"([{"type":"key","code":"KeyB","down":true}])");
  assert(!held(input.display,KEY_B));
}
