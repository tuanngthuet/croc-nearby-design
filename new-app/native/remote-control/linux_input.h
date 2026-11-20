#pragma once
// OS adapter for Croc's authenticated remote input. Event vocabulary and held
// key cleanup follow AirHand (MIT; see LICENSE.airhand). No sockets live here.
#include <flutter_linux/flutter_linux.h>
#include <gio/gio.h>
#include <gtk/gtk.h>
#include <dlfcn.h>
#include <linux/input-event-codes.h>
#include <X11/Xlib.h>
#include <X11/extensions/XTest.h>
#include <set>
#include <map>
#include <string>
#include <cmath>
#include <algorithm>
#include <cstring>

struct CrocLinuxInput {
 GDBusConnection* bus=nullptr;
 std::string session;
 guint stream=0, devices=0;
 int width=1,height=1;
 bool enabled=false,wayland=false;
 Display* display=nullptr;
 void* xlib=nullptr;void* xtst=nullptr;
 decltype(&XTestFakeKeyEvent) fakeKey=nullptr;
 decltype(&XTestFakeButtonEvent) fakeButton=nullptr;
 decltype(&XTestFakeMotionEvent) fakeMotion=nullptr;
 decltype(&XTestFakeRelativeMotionEvent) fakeRelative=nullptr;
 decltype(&XFlush) flush=nullptr;
 decltype(&XCloseDisplay) closeDisplay=nullptr;
 std::set<int> keys,buttons;
 double x=.5,y=.5;
 ~CrocLinuxInput(){release();if(display&&closeDisplay)closeDisplay(display);if(xtst)dlclose(xtst);if(xlib)dlclose(xlib);}
 void bind(GDBusConnection* b,const std::string& s,guint node,guint granted,int w,int h){bus=b;session=s;stream=node;devices=granted;width=w;height=h;wayland=true;}
 bool allow(bool on,std::string& error){
  if(!on){release();enabled=false;return true;}
  if(wayland){if(session.empty()||(devices&3)!=3){error="Hệ thống chưa cấp quyền bàn phím/chuột cho phiên chia sẻ này";return false;}}
  else if(!display){
   xlib=dlopen("libX11.so.6",RTLD_NOW|RTLD_LOCAL);xtst=dlopen("libXtst.so.6",RTLD_NOW|RTLD_LOCAL);
   if(!xlib||!xtst){error="Thiếu X11/XTest để điều khiển";return false;}
   auto open=reinterpret_cast<decltype(&XOpenDisplay)>(dlsym(xlib,"XOpenDisplay"));
   display=open?open(nullptr):nullptr;
   fakeKey=reinterpret_cast<decltype(fakeKey)>(dlsym(xtst,"XTestFakeKeyEvent"));
   fakeButton=reinterpret_cast<decltype(fakeButton)>(dlsym(xtst,"XTestFakeButtonEvent"));
   fakeMotion=reinterpret_cast<decltype(fakeMotion)>(dlsym(xtst,"XTestFakeMotionEvent"));
   fakeRelative=reinterpret_cast<decltype(fakeRelative)>(dlsym(xtst,"XTestFakeRelativeMotionEvent"));
   flush=reinterpret_cast<decltype(flush)>(dlsym(xlib,"XFlush"));closeDisplay=reinterpret_cast<decltype(closeDisplay)>(dlsym(xlib,"XCloseDisplay"));
   if(!display||!fakeKey||!fakeButton||!fakeMotion||!fakeRelative||!flush){error="Không mở được XTest";return false;}
   width=DisplayWidth(display,DefaultScreen(display));height=DisplayHeight(display,DefaultScreen(display));
  }
  enabled=true;return true;
 }
 void notify(const char* method,GVariant* args){
  if(!bus||session.empty())return;
  g_dbus_connection_call(bus,"org.freedesktop.portal.Desktop","/org/freedesktop/portal/desktop","org.freedesktop.portal.RemoteDesktop",method,args,nullptr,G_DBUS_CALL_FLAGS_NONE,1000,nullptr,nullptr,nullptr);
 }
 static GVariantBuilder options(){GVariantBuilder b;g_variant_builder_init(&b,G_VARIANT_TYPE_VARDICT);return b;}
 void move(double nx,double ny){
  x=std::max(0.0,std::min(1.0,nx));y=std::max(0.0,std::min(1.0,ny));
  if(wayland){auto opts=options();notify("NotifyPointerMotionAbsolute",g_variant_new("(oa{sv}udd)",session.c_str(),&opts,stream,x*std::max(1,width-1),y*std::max(1,height-1)));}
  else if(display){fakeMotion(display,-1,int(x*std::max(1,width-1)),int(y*std::max(1,height-1)),0);flush(display);}
 }
 void key(int code,bool down){
  if(code<=0||code>KEY_MAX)return;
  if(!down&&!keys.count(code))return;
  if(down)keys.insert(code);else keys.erase(code);
  if(wayland){auto opts=options();notify("NotifyKeyboardKeycode",g_variant_new("(oa{sv}iu)",session.c_str(),&opts,code,down?1u:0u));}
  else if(display){fakeKey(display,code+8,down,0);flush(display);}
 }
 void button(int code,bool down){
  if(!down&&!buttons.count(code))return;
  if(down)buttons.insert(code);else buttons.erase(code);
  if(wayland){auto opts=options();notify("NotifyPointerButton",g_variant_new("(oa{sv}iu)",session.c_str(),&opts,code,down?1u:0u));}
  else if(display){int n=code==BTN_LEFT?1:code==BTN_RIGHT?3:code==BTN_MIDDLE?2:code==BTN_BACK?8:9;fakeButton(display,n,down,0);flush(display);}
 }
 void release(){auto pressed=keys;for(int code:pressed)key(code,false);auto held=buttons;for(int code:held)button(code,false);}
 static FlValue* field(FlValue* e,const char* k){return fl_value_lookup_string(e,k);}
 static std::string text(FlValue* e,const char* k){auto v=field(e,k);return v&&fl_value_get_type(v)==FL_VALUE_TYPE_STRING?fl_value_get_string(v):"";}
 static double number(FlValue* e,const char* k){auto v=field(e,k);if(!v)return 0;if(fl_value_get_type(v)==FL_VALUE_TYPE_INT)return fl_value_get_int(v);if(fl_value_get_type(v)==FL_VALUE_TYPE_FLOAT)return fl_value_get_float(v);return 0;}
 static bool boolean(FlValue* e,const char* k){auto v=field(e,k);return v&&fl_value_get_type(v)==FL_VALUE_TYPE_BOOL&&fl_value_get_bool(v);}
 static int keycode(const std::string& code){
  static const std::map<std::string,int> map={
   {"Escape",KEY_ESC},{"Enter",KEY_ENTER},{"NumpadEnter",KEY_KPENTER},{"Space",KEY_SPACE},{"Backspace",KEY_BACKSPACE},{"Tab",KEY_TAB},
   {"ControlLeft",KEY_LEFTCTRL},{"ControlRight",KEY_RIGHTCTRL},{"ShiftLeft",KEY_LEFTSHIFT},{"ShiftRight",KEY_RIGHTSHIFT},{"AltLeft",KEY_LEFTALT},{"AltRight",KEY_RIGHTALT},{"MetaLeft",KEY_LEFTMETA},{"MetaRight",KEY_RIGHTMETA},
   {"ArrowLeft",KEY_LEFT},{"ArrowRight",KEY_RIGHT},{"ArrowUp",KEY_UP},{"ArrowDown",KEY_DOWN},{"Delete",KEY_DELETE},{"Insert",KEY_INSERT},{"Home",KEY_HOME},{"End",KEY_END},{"PageUp",KEY_PAGEUP},{"PageDown",KEY_PAGEDOWN},{"CapsLock",KEY_CAPSLOCK},
   {"Minus",KEY_MINUS},{"Equal",KEY_EQUAL},{"BracketLeft",KEY_LEFTBRACE},{"BracketRight",KEY_RIGHTBRACE},{"Backslash",KEY_BACKSLASH},{"Semicolon",KEY_SEMICOLON},{"Quote",KEY_APOSTROPHE},{"Backquote",KEY_GRAVE},{"Comma",KEY_COMMA},{"Period",KEY_DOT},{"Slash",KEY_SLASH},
   {"F1",KEY_F1},{"F2",KEY_F2},{"F3",KEY_F3},{"F4",KEY_F4},{"F5",KEY_F5},{"F6",KEY_F6},{"F7",KEY_F7},{"F8",KEY_F8},{"F9",KEY_F9},{"F10",KEY_F10},{"F11",KEY_F11},{"F12",KEY_F12}};
  auto found=map.find(code);if(found!=map.end())return found->second;
  const char* letters="QWERTYUIOPASDFGHJKLZXCVBNM";
  const int physical[]={KEY_Q,KEY_W,KEY_E,KEY_R,KEY_T,KEY_Y,KEY_U,KEY_I,KEY_O,KEY_P,KEY_A,KEY_S,KEY_D,KEY_F,KEY_G,KEY_H,KEY_J,KEY_K,KEY_L,KEY_Z,KEY_X,KEY_C,KEY_V,KEY_B,KEY_N,KEY_M};
  if(code.size()==4&&code.compare(0,3,"Key")==0){auto p=strchr(letters,code[3]);if(p)return physical[p-letters];}
  if(code.size()==6&&code.compare(0,5,"Digit")==0&&code[5]>='0'&&code[5]<='9')return code[5]=='0'?KEY_0:KEY_1+code[5]-'1';
  return 0;
 }
 void inject(FlValue* events){
  if(!enabled||!events||fl_value_get_type(events)!=FL_VALUE_TYPE_LIST)return;
  for(size_t i=0;i<fl_value_get_length(events);i++){
   auto e=fl_value_get_list_value(events,i);if(fl_value_get_type(e)!=FL_VALUE_TYPE_MAP)continue;
   auto type=text(e,"type");
   if(type=="releaseAll"){release();continue;}
   if(type=="mouseMove")move(number(e,"x"),number(e,"y"));
   else if(type=="mouseDelta"){
    double dx=number(e,"dx"),dy=number(e,"dy");
    if(wayland){auto opts=options();notify("NotifyPointerMotion",g_variant_new("(oa{sv}dd)",session.c_str(),&opts,dx,dy));}
    else if(display){fakeRelative(display,int(std::round(dx)),int(std::round(dy)),0);flush(display);}
   }
   else if(type=="mouseButton"){auto name=text(e,"button");button(name=="left"?BTN_LEFT:name=="right"?BTN_RIGHT:name=="middle"?BTN_MIDDLE:name=="back"?BTN_BACK:BTN_FORWARD,boolean(e,"down"));}
   else if(type=="touch" && number(e,"id")==0){move(number(e,"x"),number(e,"y"));auto phase=text(e,"phase");if(phase=="down")button(BTN_LEFT,true);else if(phase=="up"||phase=="cancel")button(BTN_LEFT,false);}
   else if(type=="key")key(keycode(text(e,"code")),boolean(e,"down"));
   else if(type=="text"){
    auto value=text(e,"text");
    if(wayland){for(const gchar* p=value.c_str();*p;p=g_utf8_next_char(p)){guint rune=g_utf8_get_char(p);guint sym=rune<=255?rune:0x01000000|rune;for(guint down:{1u,0u}){auto opts=options();notify("NotifyKeyboardKeysym",g_variant_new("(oa{sv}iu)",session.c_str(),&opts,int(sym),down));}}}
    else {gtk_clipboard_set_text(gtk_clipboard_get(GDK_SELECTION_CLIPBOARD),value.c_str(),value.size());key(KEY_LEFTCTRL,true);key(KEY_V,true);key(KEY_V,false);key(KEY_LEFTCTRL,false);}
   }else if(type=="wheel"){
    double dx=number(e,"dx"),dy=number(e,"dy");
    if(wayland){auto opts=options();g_variant_builder_add(&opts,"{sv}","finish",g_variant_new_boolean(true));notify("NotifyPointerAxis",g_variant_new("(oa{sv}dd)",session.c_str(),&opts,dx,dy));}
    else if(display){int n=std::abs(dy)>=std::abs(dx)?(dy>0?5:4):(dx>0?7:6);int ticks=std::max(1,std::min(10,int(std::max(std::abs(dx),std::abs(dy))/40)));for(int j=0;j<ticks;j++){fakeButton(display,n,true,0);fakeButton(display,n,false,0);}flush(display);}
   }else if(type=="system"){
    auto action=text(e,"action");int code=action=="back"?KEY_ESC:action=="home"?KEY_LEFTMETA:action=="volumeUp"?KEY_VOLUMEUP:action=="volumeDown"?KEY_VOLUMEDOWN:0;
    if(action=="releaseAll")release();else if(code){key(code,true);key(code,false);}else if(action=="recents"){key(KEY_LEFTALT,true);key(KEY_TAB,true);key(KEY_TAB,false);key(KEY_LEFTALT,false);}
   }
  }
 }
};
