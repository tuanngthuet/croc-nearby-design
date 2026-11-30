package com.tuanngthuet.croc_nearby_app

import android.Manifest
import android.app.*
import android.content.*
import android.content.pm.PackageManager
import android.os.Build
import android.os.IBinder
import android.provider.Settings
import org.json.JSONObject
import java.io.File
import java.util.concurrent.Executors

/** Keeps Croc transfers alive after a Flutter FCM background handler hands off. */
class SavedInboxService:Service() {
 companion object {
  private const val CHANNEL="croc-saved-inbox"
  fun schedule(context:Context) {
   try {context.startForegroundService(Intent(context,SavedInboxService::class.java))}
   catch(_:Exception) {notify(context,901,"Có thông báo Croc","Mở Croc để kiểm tra lời mời nhận tệp.")}
  }
  fun notify(context:Context,id:Int,title:String,text:String) {
   val manager=context.getSystemService(NotificationManager::class.java)
   manager.createNotificationChannel(NotificationChannel(CHANNEL,"Thiết bị Croc đã lưu",NotificationManager.IMPORTANCE_DEFAULT))
   if(Build.VERSION.SDK_INT>=33 && context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)!=PackageManager.PERMISSION_GRANTED)return
   val open=PendingIntent.getActivity(context,0,Intent(context,MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP),PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
   manager.notify(id,Notification.Builder(context,CHANNEL).setSmallIcon(android.R.drawable.stat_sys_download).setContentTitle(title).setContentText(text).setContentIntent(open).setAutoCancel(true).build())
  }
 }
 private val worker=Executors.newSingleThreadExecutor()
 @Volatile private var alive=true
 override fun onCreate(){super.onCreate();val manager=getSystemService(NotificationManager::class.java);manager.createNotificationChannel(NotificationChannel(CHANNEL,"Thiết bị Croc đã lưu",NotificationManager.IMPORTANCE_DEFAULT));startForeground(900,Notification.Builder(this,CHANNEL).setSmallIcon(android.R.drawable.stat_sys_download).setContentTitle("Croc").setContentText("Đang kiểm tra lời mời từ thiết bị đã lưu").build())}
 override fun onStartCommand(intent:Intent?,flags:Int,startId:Int):Int {
  worker.execute {
   try {
    MainActivity.ensureSavedPlatform(applicationContext)
    val cfg=JSONObject().put("Home",filesDir.path).put("Config",File(filesDir,"config").path).put("Cache",cacheDir.path)
      .put("Name",Settings.Global.getString(contentResolver,"device_name")?:Build.MODEL)
      .put("Binding",Settings.Secure.getString(contentResolver,Settings.Secure.ANDROID_ID))
    if(!NativeBridge.savedBackground(cfg.toString())){notify(this,901,"Croc","Mở app để kiểm tra lời mời.");return@execute}
    var state=JSONObject(NativeBridge.savedStatus())
    val token=getSharedPreferences("croc-push",MODE_PRIVATE).getString("token","")?:""
    NativeBridge.savedCommand(JSONObject().put("operation","configure").put("platform","android").put("token",token).toString())
    val push=intent?.getStringExtra("push_data")
    if(push!=null)NativeBridge.savedCommand(JSONObject().put("operation","push").put("push",JSONObject(push)).toString())
    NativeBridge.savedWake(token)
    val until=System.currentTimeMillis()+90000
    while(alive&&System.currentTimeMillis()<until) {
     Thread.sleep(1000);state=JSONObject(NativeBridge.savedStatus())
     if(!MainActivity.savedForeground)SavedFilePublisher.publishBackground(applicationContext,state)
     val offers=state.optJSONArray("offers")
     if(offers!=null&&offers.length()>0){notify(this,901,"Có thiết bị muốn gửi tệp","Croc đang tự động nhận từ thiết bị đã ghép đôi.")}
     val active=state.optJSONObject("active")
     if(active!=null) {
      // Croc performs the transfer; the foreground service only keeps its
      // process alive. SAF publication is recovered by the UI from durable jobs.
      while(alive&&JSONObject(NativeBridge.savedStatus()).optJSONObject("active")!=null){Thread.sleep(1000);if(MainActivity.savedForeground)break}
      if(!MainActivity.savedForeground)SavedFilePublisher.publishBackground(applicationContext,JSONObject(NativeBridge.savedStatus()))
      if(JSONObject(NativeBridge.savedStatus()).optJSONObject("active")==null)notify(this,902,"Lượt truyền Croc đã kết thúc","Croc đã xử lý lượt truyền. Mở app để xem kết quả.")
     }
     if(MainActivity.savedForeground)break
    }
   }catch(_:Exception){notify(this,901,"Croc","Mở app để kiểm tra thông báo thiết bị.")}
   finally {stopSelf(startId)}
  }
  return START_NOT_STICKY
 }
 override fun onBind(intent:Intent?):IBinder?=null
 override fun onDestroy(){alive=false;worker.shutdown();super.onDestroy()}
}
