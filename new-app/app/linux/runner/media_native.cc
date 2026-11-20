#include "media_native.h"
#include <gst/app/gstappsink.h>
#include <gst/app/gstappsrc.h>
#include <gst/video/video.h>
#include <gio/gunixfdlist.h>
#include <dlfcn.h>
#include <unistd.h>
#include <atomic>
#include <mutex>
#include <thread>
#include <vector>
#include <string>
#include <cstring>
#include <cstdio>
#include <functional>
#include <memory>
#include "../../../native/remote-control/linux_input.h"

struct PixelState {
  std::mutex mutex;
  std::vector<uint8_t> front, pending;
  uint32_t width=1,height=1,front_width=1,front_height=1;
};
typedef struct {FlPixelBufferTexture parent;PixelState* pixels;} CrocTexture;
typedef struct {FlPixelBufferTextureClass parent;} CrocTextureClass;
G_DEFINE_TYPE(CrocTexture,croc_texture,fl_pixel_buffer_texture_get_type())
static gboolean copy_pixels(FlPixelBufferTexture* texture,const uint8_t** data,uint32_t* w,uint32_t* h,GError**) {
  auto p=reinterpret_cast<CrocTexture*>(texture)->pixels;
  std::lock_guard<std::mutex> lock(p->mutex);
  if(!p->pending.empty()){p->front.swap(p->pending);p->pending.clear();p->front_width=p->width;p->front_height=p->height;}
  *data=p->front.data();*w=p->front_width;*h=p->front_height;return TRUE;
}
static void texture_finalize(GObject* object) {delete reinterpret_cast<CrocTexture*>(object)->pixels;G_OBJECT_CLASS(croc_texture_parent_class)->finalize(object);}
static void croc_texture_class_init(CrocTextureClass* klass){FL_PIXEL_BUFFER_TEXTURE_CLASS(klass)->copy_pixels=copy_pixels;G_OBJECT_CLASS(klass)->finalize=texture_finalize;}
static void croc_texture_init(CrocTexture* self){self->pixels=new PixelState;self->pixels->front={0,0,0,255};}

struct MediaNative {
  CrocLinuxInput input;
  guint input_poll=0;
  bool input_injected=false;
  char* (*poll_input)(uint64_t)=nullptr;
  int (*video_format)(uint64_t,int,int)=nullptr;
  std::string portal_api="org.freedesktop.portal.RemoteDesktop";
  guint portal_devices=0;
  int capture_max_width=2560,capture_max_height=1080;
  FlView* flutter_view=nullptr;
  bool fullscreen_active=false, was_fullscreen=false;
  FlTextureRegistrar* registrar=nullptr;
  CrocTexture* texture=nullptr;
  uint64_t handle=0;
  void* library=nullptr;
  int (*push)(uint64_t,void*,int,uint64_t,int)=nullptr;
  int (*read)(uint64_t,void*,int,uint64_t*,int*)=nullptr;
  char* (*status)(uint64_t)=nullptr;
  void (*free_string)(char*)=nullptr;
  void (*stop_media)(uint64_t)=nullptr;
  GstElement* pipeline=nullptr;
  std::atomic<bool> running{false};
  std::atomic<uint64_t> input_frames{0},decoded_frames{0};
  std::atomic<int> video_width{1280},video_height{720};
  std::mutex error_mutex;
  std::string last_error;
  std::thread thread;
  GDBusConnection* bus=nullptr;
  std::string portal_session;
  int pipewire_fd=-1;
  guint closed_signal=0;
  uint64_t generation=0;
  gint64 last_keyframe=0;
  int current_bitrate=8000;
  std::shared_ptr<std::atomic<bool>> alive=std::make_shared<std::atomic<bool>>(true);
  std::vector<std::string> portal_requests;

  bool attach(uint64_t value) {
    handle=value;
    if(library)return true;
    const char* path=g_getenv("CROC_ENGINE_LIBRARY");
    library=dlopen(path?path:"libcroc_engine.so",RTLD_NOW|RTLD_LOCAL);
    if(!library)return false;
    push=reinterpret_cast<decltype(push)>(dlsym(library,"CrocEnginePushMedia"));
    read=reinterpret_cast<decltype(read)>(dlsym(library,"CrocEngineReadMedia"));
    status=reinterpret_cast<decltype(status)>(dlsym(library,"CrocEngineMediaStatus"));
    poll_input=reinterpret_cast<decltype(poll_input)>(dlsym(library,"CrocEnginePollRemoteInput"));
    video_format=reinterpret_cast<decltype(video_format)>(dlsym(library,"CrocEngineMediaVideoFormat"));
    free_string=reinterpret_cast<decltype(free_string)>(dlsym(library,"CrocEngineFreeString"));
    stop_media=reinterpret_cast<decltype(stop_media)>(dlsym(library,"CrocEngineMediaStop"));
    return push&&read&&status&&free_string&&stop_media;
  }
  bool live(bool encoding=false){
    if(pipeline){
      auto bus=gst_element_get_bus(pipeline);
      auto message=gst_bus_pop_filtered(bus,GST_MESSAGE_ERROR);gst_object_unref(bus);
      if(message){GError* error=nullptr;gchar* debug=nullptr;gst_message_parse_error(message,&error,&debug);
        {std::lock_guard<std::mutex> lock(error_mutex);last_error=error?error->message:"GStreamer failed";}
        if(error)g_error_free(error);g_free(debug);gst_message_unref(message);stop_media(handle);return false;}
    }
    char* raw=status(handle);bool result=raw&&!strstr(raw,"\"state\":\"off\"");
    if(encoding && raw && pipeline){
      auto encoder=gst_bin_get_by_name(GST_BIN(pipeline),"encoder");
      if(encoder){
        auto value=strstr(raw,"\"target_bitrate\":");int bitrate=8000000;
        if(value)sscanf(value,"\"target_bitrate\":%d",&bitrate);
        bitrate=CLAMP(bitrate/1000,1000,20000);
        if(bitrate!=current_bitrate){g_object_set(encoder,"bitrate",bitrate,nullptr);current_bitrate=bitrate;}
        if(strstr(raw,"\"keyframe_requested\":true") && g_get_monotonic_time()-last_keyframe>200000){
          gst_element_send_event(encoder,gst_video_event_new_upstream_force_key_unit(GST_CLOCK_TIME_NONE,TRUE,0));last_keyframe=g_get_monotonic_time();
        }
        gst_object_unref(encoder);
      }
    }
    free_string(raw);return result;
  }
  void stop() {
    generation++;running=false;
    input.release();input.enabled=false;input.session.clear();portal_devices=0;
    if(bus){for(const auto& path:portal_requests)g_dbus_connection_call(bus,"org.freedesktop.portal.Desktop",path.c_str(),"org.freedesktop.portal.Request","Close",nullptr,nullptr,G_DBUS_CALL_FLAGS_NONE,1000,nullptr,nullptr,nullptr);portal_requests.clear();}
    if(thread.joinable())thread.join();
    if(pipeline){gst_element_set_state(pipeline,GST_STATE_NULL);gst_object_unref(pipeline);pipeline=nullptr;}
    if(texture){fl_texture_registrar_unregister_texture(registrar,FL_TEXTURE(texture));g_object_unref(texture);texture=nullptr;}
    if(pipewire_fd>=0){close(pipewire_fd);pipewire_fd=-1;}
    if(bus && closed_signal){g_dbus_connection_signal_unsubscribe(bus,closed_signal);closed_signal=0;}
    if(bus && !portal_session.empty()){
      g_dbus_connection_call(bus,"org.freedesktop.portal.Desktop",portal_session.c_str(),"org.freedesktop.portal.Session","Close",nullptr,nullptr,G_DBUS_CALL_FLAGS_NONE,1000,nullptr,nullptr,nullptr);
      portal_session.clear();
    }
  }
  bool create_pipeline(const std::string& description,std::string& error) {
    input_frames=0;decoded_frames=0;
    {std::lock_guard<std::mutex> lock(error_mutex);last_error.clear();}
    GError* e=nullptr;pipeline=gst_parse_launch(description.c_str(),&e);
    if(e){error=e->message;g_error_free(e);if(pipeline){gst_object_unref(pipeline);pipeline=nullptr;}return false;}
    if(!pipeline){error="Could not create GStreamer pipeline";return false;}
    if(gst_element_set_state(pipeline,GST_STATE_PLAYING)==GST_STATE_CHANGE_FAILURE){error="Không khởi động được capture/codec H.264";gst_object_unref(pipeline);pipeline=nullptr;return false;}
    return true;
  }
  bool capture(const std::string& source,std::string& error) {
    if(!create_pipeline(source+" ! videoconvert ! videoscale ! video/x-raw,format=I420,width=[16,"+std::to_string(capture_max_width)+"],height=[16,"+std::to_string(capture_max_height)+"],pixel-aspect-ratio=1/1,colorimetry=bt709 ! x264enc name=encoder tune=zerolatency speed-preset=veryfast threads=0 sliced-threads=true bitrate=8000 vbv-buf-capacity=100 key-int-max=120 bframes=0 byte-stream=true ! h264parse config-interval=-1 ! video/x-h264,profile=high,stream-format=byte-stream,alignment=au ! appsink name=encoded max-buffers=2 drop=true sync=false",error))return false;
    running=true;
    thread=std::thread([this]{
      auto sink=gst_bin_get_by_name(GST_BIN(pipeline),"encoded");
      GstClockTime first_pts=GST_CLOCK_TIME_NONE;
      bool announced=false;
      while(running && live(true)) {
        GstSample* sample=gst_app_sink_try_pull_sample(GST_APP_SINK(sink),100*GST_MSECOND);
        if(!sample){if(gst_app_sink_is_eos(GST_APP_SINK(sink)))break;continue;}
        if(!announced && video_format){int w=0,h=0;const auto caps=gst_sample_get_caps(sample);const auto structure=caps?gst_caps_get_structure(caps,0):nullptr;if(structure && gst_structure_get_int(structure,"width",&w) && gst_structure_get_int(structure,"height",&h)){video_width=w;video_height=h;announced=video_format(handle,w,h)!=0;}}
        GstBuffer* buffer=gst_sample_get_buffer(sample);GstMapInfo map;
        if(gst_buffer_map(buffer,&map,GST_MAP_READ)){
          if(first_pts==GST_CLOCK_TIME_NONE && GST_BUFFER_PTS_IS_VALID(buffer))first_pts=GST_BUFFER_PTS(buffer);
          uint64_t timestamp=GST_BUFFER_PTS_IS_VALID(buffer) && GST_BUFFER_PTS(buffer)>=first_pts?(GST_BUFFER_PTS(buffer)-first_pts)/1000:0;
          if(push(handle,map.data,map.size,timestamp,GST_BUFFER_FLAG_IS_SET(buffer,GST_BUFFER_FLAG_DELTA_UNIT)?0:1))input_frames++;
          gst_buffer_unmap(buffer,&map);
        }
        gst_sample_unref(sample);
      }
      gst_object_unref(sink);running=false;stop_media(handle);
    });return true;
  }
  int64_t view(std::string& error) {
    stop();
    texture=reinterpret_cast<CrocTexture*>(g_object_new(croc_texture_get_type(),nullptr));
    if(!fl_texture_registrar_register_texture(registrar,FL_TEXTURE(texture))){error="Không đăng ký được video texture";g_object_unref(texture);texture=nullptr;return -1;}
    if(!create_pipeline("appsrc name=video format=time is-live=true block=false max-buffers=2 leaky-type=downstream caps=video/x-h264,stream-format=byte-stream,alignment=au ! h264parse ! avdec_h264 ! videoconvert ! video/x-raw,format=RGBA ! appsink name=rendered sync=false max-buffers=1 drop=true",error)){stop();return -1;}
    auto source=gst_bin_get_by_name(GST_BIN(pipeline),"video");
    auto sink=gst_bin_get_by_name(GST_BIN(pipeline),"rendered");
    running=true;
    thread=std::thread([this,source,sink]{
      std::vector<uint8_t> encoded(4<<20);
      while(running && live()) {
        uint64_t pts=0;int flags=0;
        int n=read(handle,encoded.data(),encoded.size(),&pts,&flags);
        if(n>0){GstBuffer* buffer=gst_buffer_new_allocate(nullptr,n,nullptr);gst_buffer_fill(buffer,0,encoded.data(),n);GST_BUFFER_PTS(buffer)=pts*1000;if(gst_app_src_push_buffer(GST_APP_SRC(source),buffer)==GST_FLOW_OK)input_frames++;}
        GstSample* sample=gst_app_sink_try_pull_sample(GST_APP_SINK(sink),5*GST_MSECOND);
        if(!sample)continue;
        GstVideoInfo info;GstVideoFrame frame;
        if(gst_video_info_from_caps(&info,gst_sample_get_caps(sample)) && info.width<=4096 && info.height<=4096 && uint64_t(info.width)*info.height<=8*1024*1024 && gst_video_frame_map(&frame,&info,gst_sample_get_buffer(sample),GST_MAP_READ)) {
          auto p=texture->pixels;
          {std::lock_guard<std::mutex> lock(p->mutex);p->width=info.width;p->height=info.height;p->pending.resize(info.width*info.height*4);
          for(int row=0;row<info.height;row++)memcpy(p->pending.data()+row*info.width*4,static_cast<uint8_t*>(GST_VIDEO_FRAME_PLANE_DATA(&frame,0))+row*GST_VIDEO_FRAME_PLANE_STRIDE(&frame,0),info.width*4);}
          gst_video_frame_unmap(&frame);
          fl_texture_registrar_mark_texture_frame_available(registrar,FL_TEXTURE(texture));
          video_width=info.width;video_height=info.height;
          decoded_frames++;
        }
        gst_sample_unref(sample);
      }
      gst_object_unref(source);gst_object_unref(sink);running=false;
    });
    return fl_texture_get_id(FL_TEXTURE(texture));
  }

  using PortalCallback=std::function<void(guint,GVariant*)>;
  void request(const char* method,GVariant* parameters,const std::string& token,PortalCallback cb) {
    std::string sender=g_dbus_connection_get_unique_name(bus);sender.erase(0,1);for(char& c:sender)if(c=='.')c='_';
    std::string path="/org/freedesktop/portal/desktop/request/"+sender+"/"+token;
    portal_requests.push_back(path);
    struct Response {GDBusConnection* bus;guint subscription;PortalCallback cb;};
    auto response=new Response{G_DBUS_CONNECTION(g_object_ref(bus)),0,std::move(cb)};
    response->subscription=g_dbus_connection_signal_subscribe(bus,"org.freedesktop.portal.Desktop","org.freedesktop.portal.Request","Response",path.c_str(),nullptr,G_DBUS_SIGNAL_FLAGS_NONE,[](GDBusConnection*,const gchar*,const gchar*,const gchar*,const gchar*,GVariant* p,gpointer data){
      auto r=static_cast<Response*>(data);guint code;GVariant* results;g_variant_get(p,"(u@a{sv})",&code,&results);
      auto callback=std::move(r->cb);auto connection=r->bus;guint sub=r->subscription;
      g_dbus_connection_signal_unsubscribe(connection,sub);callback(code,results);g_variant_unref(results);
    },response,[](gpointer data){auto response=static_cast<Response*>(data);g_object_unref(response->bus);delete response;});
    GError* error=nullptr;
    GVariant* reply=g_dbus_connection_call_sync(bus,"org.freedesktop.portal.Desktop","/org/freedesktop/portal/desktop",(!strcmp(method,"SelectSources")?"org.freedesktop.portal.ScreenCast":portal_api.c_str()),method,parameters,G_VARIANT_TYPE("(o)"),G_DBUS_CALL_FLAGS_NONE,5000,nullptr,&error);
    if(reply)g_variant_unref(reply);
    if(error){auto callback=std::move(response->cb);g_dbus_connection_signal_unsubscribe(bus,response->subscription);callback(2,nullptr);g_error_free(error);}
  }
  void portal(FlMethodCall* call) {
    if(!bus)bus=g_bus_get_sync(G_BUS_TYPE_SESSION,nullptr,nullptr);
    if(!bus){fl_method_call_respond_error(call,"portal_unavailable","Không kết nối được ScreenCast portal",nullptr,nullptr);g_object_unref(call);return;}
    GError* probe_error=nullptr;
    GVariant* probe=g_dbus_connection_call_sync(bus,"org.freedesktop.portal.Desktop","/org/freedesktop/portal/desktop","org.freedesktop.DBus.Properties","Get",g_variant_new("(ss)","org.freedesktop.portal.RemoteDesktop","AvailableDeviceTypes"),G_VARIANT_TYPE("(v)"),G_DBUS_CALL_FLAGS_NONE,1000,nullptr,&probe_error);
    portal_api=probe?"org.freedesktop.portal.RemoteDesktop":"org.freedesktop.portal.ScreenCast";
    if(probe)g_variant_unref(probe);if(probe_error)g_error_free(probe_error);
    const auto gen=generation;
    auto guard=alive;
    auto finish=[this,call,gen,guard](bool ok,const std::string& message){
      if(!guard->load()){g_object_unref(call);return;}
      if(gen!=generation){fl_method_call_respond_error(call,"cancelled","Đã dừng yêu cầu capture",nullptr,nullptr);g_object_unref(call);return;}
      if(ok)fl_method_call_respond_success(call,nullptr,nullptr);
      else {if(stop_media)stop_media(handle);fl_method_call_respond_error(call,"capture_unavailable",message.c_str(),nullptr,nullptr);}
      g_object_unref(call);
    };
    std::string token="croc"+std::to_string(g_get_monotonic_time());
    GVariantBuilder opts;g_variant_builder_init(&opts,G_VARIANT_TYPE_VARDICT);
    g_variant_builder_add(&opts,"{sv}","handle_token",g_variant_new_string(token.c_str()));
    std::string session_token=token+"s";
    g_variant_builder_add(&opts,"{sv}","session_handle_token",g_variant_new_string(session_token.c_str()));
    request("CreateSession",g_variant_new("(a{sv})",&opts),token,[this,gen,finish,guard](guint code,GVariant* results){
      if(!guard->load()){finish(false,"");return;}
      const char* session=nullptr;
      // ScreenCast's historical wire ABI returns this object path as a
      // string. Accept both encodings and validate before sending an 'o'.
      bool valid=results && (g_variant_lookup(results,"session_handle","&s",&session) || g_variant_lookup(results,"session_handle","&o",&session));
      if(code || gen!=generation || !valid || !g_variant_is_object_path(session)){finish(false,"Không tạo được phiên chia sẻ màn hình");return;}
      portal_session=session;
      auto selectSources=[this,gen,finish,guard](){
      GVariantBuilder select;g_variant_builder_init(&select,G_VARIANT_TYPE_VARDICT);
      std::string token="croc"+std::to_string(g_get_monotonic_time());
      g_variant_builder_add(&select,"{sv}","handle_token",g_variant_new_string(token.c_str()));
      g_variant_builder_add(&select,"{sv}","types",g_variant_new_uint32(1));
      g_variant_builder_add(&select,"{sv}","multiple",g_variant_new_boolean(false));
      g_variant_builder_add(&select,"{sv}","cursor_mode",g_variant_new_uint32(2));
      request("SelectSources",g_variant_new("(oa{sv})",portal_session.c_str(),&select),token,[this,gen,finish,guard](guint code,GVariant*){
        if(!guard->load()){finish(false,"");return;}
        if(code || gen!=generation){finish(false,"Quyền capture bị từ chối");return;}
        GVariantBuilder start;g_variant_builder_init(&start,G_VARIANT_TYPE_VARDICT);
        std::string token="croc"+std::to_string(g_get_monotonic_time());
        g_variant_builder_add(&start,"{sv}","handle_token",g_variant_new_string(token.c_str()));
        request("Start",g_variant_new("(osa{sv})",portal_session.c_str(),"",&start),token,[this,gen,finish,guard](guint code,GVariant* results){
          if(!guard->load()){finish(false,"");return;}
          if(code || gen!=generation){finish(false,"Bạn đã dừng chọn màn hình");return;}
          GVariant* streams=g_variant_lookup_value(results,"streams",G_VARIANT_TYPE("a(ua{sv})"));
          if(!streams || !g_variant_n_children(streams)){if(streams)g_variant_unref(streams);finish(false,"Không có màn hình để chia sẻ");return;}
          GVariant* item=g_variant_get_child_value(streams,0);guint node;GVariant* properties;
          g_variant_get(item,"(u@a{sv})",&node,&properties);
          gint source_width=1920,source_height=1080;
          g_variant_lookup(properties,"size","(ii)",&source_width,&source_height);
          capture_max_width=source_height>source_width?1080:2560;capture_max_height=source_height>source_width?2560:1080;
          g_variant_lookup(results,"devices","u",&portal_devices);
          input.bind(bus,portal_session,node,portal_devices,source_width,source_height);
          g_variant_unref(properties);g_variant_unref(item);g_variant_unref(streams);
          GUnixFDList* fds=nullptr;GError* error=nullptr;
          GVariantBuilder empty;g_variant_builder_init(&empty,G_VARIANT_TYPE_VARDICT);
          GVariant* reply=g_dbus_connection_call_with_unix_fd_list_sync(bus,"org.freedesktop.portal.Desktop","/org/freedesktop/portal/desktop","org.freedesktop.portal.ScreenCast","OpenPipeWireRemote",g_variant_new("(oa{sv})",portal_session.c_str(),&empty),G_VARIANT_TYPE("(h)"),G_DBUS_CALL_FLAGS_NONE,5000,nullptr,&fds,nullptr,&error);
          if(!reply){if(error)g_error_free(error);finish(false,"Không mở được PipeWire");return;}
          gint fd;g_variant_get(reply,"(h)",&fd);pipewire_fd=g_unix_fd_list_get(fds,fd,nullptr);g_object_unref(fds);g_variant_unref(reply);
          closed_signal=g_dbus_connection_signal_subscribe(bus,"org.freedesktop.portal.Desktop","org.freedesktop.portal.Session","Closed",portal_session.c_str(),nullptr,G_DBUS_SIGNAL_FLAGS_NONE,[](GDBusConnection*,const gchar*,const gchar*,const gchar*,const gchar*,GVariant*,gpointer data){auto self=static_cast<MediaNative*>(data);self->running=false;self->stop_media(self->handle);},this,nullptr);
          std::string message;
          bool ok=capture("pipewiresrc fd="+std::to_string(pipewire_fd)+" path="+std::to_string(node)+" do-timestamp=true ! videorate ! video/x-raw,framerate=30/1",message);
          finish(ok,message);
        });
      });
      };
      if(portal_api=="org.freedesktop.portal.ScreenCast"){selectSources();return;}
      GVariantBuilder devices;g_variant_builder_init(&devices,G_VARIANT_TYPE_VARDICT);
      std::string token="croc"+std::to_string(g_get_monotonic_time());
      g_variant_builder_add(&devices,"{sv}","handle_token",g_variant_new_string(token.c_str()));
      g_variant_builder_add(&devices,"{sv}","types",g_variant_new_uint32(3));
      request("SelectDevices",g_variant_new("(oa{sv})",portal_session.c_str(),&devices),token,[finish,selectSources](guint code,GVariant*){
        if(code){finish(false,"Hệ thống từ chối quyền chia sẻ/điều khiển");return;}
        selectSources();
      });
    });
  }
};

// Xwayland root capture can fail inside ximagesrc. Keep using the
// ScreenCast portal even if a launcher only preserved the session type.
static bool wayland_session(){
  const char* display=g_getenv("WAYLAND_DISPLAY");
  const char* kind=g_getenv("XDG_SESSION_TYPE");
  return (display && *display) || (kind && !strcmp(kind,"wayland"));
}
static bool has_factory(const char* name){auto f=gst_element_factory_find(name);if(!f)return false;gst_object_unref(f);return true;}
static void method_call(FlMethodChannel*,FlMethodCall* call,gpointer data) {
  auto self=static_cast<MediaNative*>(data);const char* name=fl_method_call_get_name(call);auto args=fl_method_call_get_args(call);
  if(!strcmp(name,"windowFullscreen")){
    auto window=gtk_widget_get_toplevel(GTK_WIDGET(self->flutter_view));
    if(!GTK_IS_WINDOW(window)){fl_method_call_respond_error(call,"window_unavailable","Không tìm thấy cửa sổ Croc",nullptr,nullptr);return;}
    bool enabled=fl_value_get_bool(args);
    if(enabled && !self->fullscreen_active){
      auto native=gtk_widget_get_window(window);
      self->was_fullscreen=native && (gdk_window_get_state(native)&GDK_WINDOW_STATE_FULLSCREEN);
      self->fullscreen_active=true;
      gtk_window_fullscreen(GTK_WINDOW(window));
    }else if(!enabled && self->fullscreen_active){
      if(!self->was_fullscreen)gtk_window_unfullscreen(GTK_WINDOW(window));
      self->fullscreen_active=false;
    }
    fl_method_call_respond_success(call,nullptr,nullptr);
  }else if(!strcmp(name,"attach")){
    if(self->attach(fl_value_get_int(args)))fl_method_call_respond_success(call,nullptr,nullptr);
    else fl_method_call_respond_error(call,"engine_unavailable",dlerror(),nullptr,nullptr);
  }else if(!strcmp(name,"remoteControlEnable")){
    std::string error;
    if(self->input.allow(fl_value_get_bool(args),error))fl_method_call_respond_success(call,nullptr,nullptr);
    else fl_method_call_respond_error(call,"input_permission",error.c_str(),nullptr,nullptr);
  }else if(!strcmp(name,"mediaProbe")){
    bool wayland=wayland_session();
    bool ok=has_factory("x264enc")&&has_factory("h264parse")&&has_factory("avdec_h264")&&has_factory(wayland?"pipewiresrc":"ximagesrc");
    g_autoptr(FlValue) value=fl_value_new_map();
    fl_value_set_string_take(value,"available",fl_value_new_bool(ok));
    fl_value_set_string_take(value,"reason",fl_value_new_string(ok?"":"Cần GStreamer: plugins-good, plugins-bad, plugins-ugly, libav và pipewire"));
    fl_method_call_respond_success(call,value,nullptr);
  }else if(!strcmp(name,"mediaMetrics")){
    g_autoptr(FlValue) value=fl_value_new_map();
    fl_value_set_string_take(value,"input_frames",fl_value_new_int(self->input_frames.load()));
    fl_value_set_string_take(value,"decoded_frames",fl_value_new_int(self->decoded_frames.load()));
    fl_value_set_string_take(value,"width",fl_value_new_int(self->video_width.load()));
    fl_value_set_string_take(value,"height",fl_value_new_int(self->video_height.load()));
    {std::lock_guard<std::mutex> lock(self->error_mutex);fl_value_set_string_take(value,"error",self->last_error.empty()?fl_value_new_null():fl_value_new_string(self->last_error.c_str()));}
    fl_method_call_respond_success(call,value,nullptr);
  }else if(!strcmp(name,"mediaStop")){self->stop();fl_method_call_respond_success(call,nullptr,nullptr);
  }else if(!strcmp(name,"mediaView")){
    std::string error;auto id=self->view(error);
    if(id<0)fl_method_call_respond_error(call,"decode_unavailable",error.c_str(),nullptr,nullptr);
    else {g_autoptr(FlValue) value=fl_value_new_int(id);fl_method_call_respond_success(call,value,nullptr);}
  }else if(!strcmp(name,"mediaCapture")){
    self->stop();
    if(wayland_session()){self->portal(FL_METHOD_CALL(g_object_ref(call)));return;}
    // Explicit X11 confirmation is required even though X11 has no OS prompt.
    GtkWidget* dialog=gtk_message_dialog_new(nullptr,GTK_DIALOG_MODAL,GTK_MESSAGE_QUESTION,GTK_BUTTONS_OK_CANCEL,"Cho phép Croc chia sẻ toàn bộ màn hình X11?");
    gint answer=gtk_dialog_run(GTK_DIALOG(dialog));gtk_widget_destroy(dialog);
    std::string error;
    bool ok=answer==GTK_RESPONSE_OK && self->capture("ximagesrc use-damage=false show-pointer=true ! video/x-raw,framerate=30/1",error);
    if(ok)fl_method_call_respond_success(call,nullptr,nullptr);else fl_method_call_respond_error(call,"capture_unavailable",error.empty()?"Bạn đã từ chối chia sẻ màn hình":error.c_str(),nullptr,nullptr);
  }else fl_method_call_respond_not_implemented(call,nullptr);
}
void croc_native_register(FlView* view) {
  gst_init(nullptr,nullptr);
  auto self=new MediaNative;
  self->flutter_view=view;
  self->input.wayland=wayland_session();
  self->input_poll=g_timeout_add(8,[](gpointer data)->gboolean{
    auto self=static_cast<MediaNative*>(data);
    if(!self->poll_input||!self->input.enabled)return G_SOURCE_CONTINUE;
    char* status=self->status(self->handle);
    bool active=status&&strstr(status,"\"control_allowed\":true")&&strstr(status,"\"direction\":\"send\"");
    if(status)self->free_string(status);
    if(!active){if(self->input_injected){self->input.release();self->input_injected=false;}return G_SOURCE_CONTINUE;}
    char* raw=self->poll_input(self->handle);
    if(raw){
      g_autoptr(FlJsonMessageCodec) codec=fl_json_message_codec_new();
      g_autoptr(GBytes) bytes=g_bytes_new(raw,strlen(raw));
      g_autoptr(FlValue) events=fl_message_codec_decode_message(FL_MESSAGE_CODEC(codec),bytes,nullptr);
      self->input.inject(events);self->input_injected=true;self->free_string(raw);
    }
    return G_SOURCE_CONTINUE;
  },self);
  self->registrar=fl_engine_get_texture_registrar(fl_view_get_engine(view));
  g_autoptr(FlStandardMethodCodec) codec=fl_standard_method_codec_new();
  auto channel=fl_method_channel_new(fl_engine_get_binary_messenger(fl_view_get_engine(view)),"croc/native",FL_METHOD_CODEC(codec));
  fl_method_channel_set_method_call_handler(channel,method_call,self,[](gpointer data){auto s=static_cast<MediaNative*>(data);s->alive->store(false);if(s->input_poll)g_source_remove(s->input_poll);s->stop();if(s->bus)g_object_unref(s->bus);delete s;});
  g_object_unref(channel);
}
