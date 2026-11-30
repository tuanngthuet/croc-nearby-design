package com.tuanngthuet.croc_nearby_app

import android.app.*
import android.content.Context
import android.content.Intent
import android.media.projection.MediaProjectionManager
import android.os.IBinder

class ProjectionService:Service() {
    private var media:AndroidMedia?=null
    private val handler=android.os.Handler(android.os.Looper.getMainLooper())
    private val monitor=object:Runnable {
        override fun run(){if(org.json.JSONObject(NativeBridge.status()).optString("state")=="off")stopSelf() else handler.postDelayed(this,250)}
    }
    companion object {
        fun start(context:Context,code:Int,data:Intent) {
            context.startForegroundService(Intent(context,ProjectionService::class.java).putExtra("code",code).putExtra("data",data))
        }
    }
    override fun onStartCommand(intent:Intent?,flags:Int,id:Int):Int {
        val manager=getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(NotificationChannel("screen","Chia sẻ màn hình",NotificationManager.IMPORTANCE_LOW))
        val stop=PendingIntent.getService(this,2,Intent(this,ProjectionService::class.java).setAction("stop"),PendingIntent.FLAG_IMMUTABLE)
        startForeground(2,Notification.Builder(this,"screen").setSmallIcon(android.R.drawable.presence_video_online).setContentTitle("Croc đang chia sẻ màn hình").setContentText("Thiết bị đã xác minh đang xem màn hình của bạn").setOngoing(true).addAction(Notification.Action.Builder(null,"Dừng chia sẻ",stop).build()).build())
        if(intent?.action=="stop"){NativeBridge.stopMedia();stopSelf();return START_NOT_STICKY}
        try {
            @Suppress("DEPRECATION") val data=intent?.getParcelableExtra<Intent>("data") ?: error("Missing capture consent")
            val capture=(getSystemService(MEDIA_PROJECTION_SERVICE) as MediaProjectionManager).getMediaProjection(intent.getIntExtra("code",0),data) ?: error("Capture permission unavailable")
            media?.close();media=AndroidMedia(this);media!!.startEncoder(capture)
            handler.removeCallbacks(monitor);handler.postDelayed(monitor,250)
        }catch(e:Exception){android.util.Log.e("CrocMedia","Projection failed",e);NativeBridge.stopMedia();stopSelf()}
        return START_NOT_STICKY
    }
    override fun onDestroy(){handler.removeCallbacks(monitor);media?.close();media=null;super.onDestroy()}
    override fun onBind(intent:Intent?):IBinder?=null
}
