package com.tuanngthuet.croc_nearby_app

import android.app.*
import android.content.Intent
import android.os.IBinder

class TransferService : Service() {
    private var cpuLock:android.os.PowerManager.WakeLock?=null
    private var wifiLock:android.net.wifi.WifiManager.WifiLock?=null
    // A foreground notification keeps the process important, but is not a
    // CPU/radio lock. Scope both locks to the explicit active device session.
    private fun holdSessionResources(){
        try{
            val cpu=cpuLock ?: getSystemService(android.os.PowerManager::class.java)
                .newWakeLock(android.os.PowerManager.PARTIAL_WAKE_LOCK,"croc:connection")
                .apply{setReferenceCounted(false);cpuLock=this}
            if(!cpu.isHeld)cpu.acquire(10*60*1000L)
        }catch(e:Exception){android.util.Log.w("CrocTransfer","CPU lock unavailable: ${e.javaClass.simpleName}")}
        try{
            val wifi=wifiLock ?: (applicationContext.getSystemService(WIFI_SERVICE) as android.net.wifi.WifiManager)
                .createWifiLock(android.net.wifi.WifiManager.WIFI_MODE_FULL_HIGH_PERF,"croc:connection")
                .apply{setReferenceCounted(false);wifiLock=this}
            if(!wifi.isHeld)wifi.acquire()
        }catch(e:Exception){android.util.Log.w("CrocTransfer","Wi-Fi lock unavailable: ${e.javaClass.simpleName}")}
    }
    private fun releaseSessionResources(){
        try{cpuLock?.let{if(it.isHeld)it.release()}}catch(_:Exception){};cpuLock=null
        try{wifiLock?.let{if(it.isHeld)it.release()}}catch(_:Exception){};wifiLock=null
    }
    private val handler=android.os.Handler(android.os.Looper.getMainLooper())
    private val monitor=object:Runnable {
        override fun run(){if(!NativeBridge.transferActive())stopSelf() else {holdSessionResources();handler.postDelayed(this,500)}}
    }
    override fun onCreate() {
        super.onCreate()
        val manager = getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(NotificationChannel("transfers", "Truyền dữ liệu", NotificationManager.IMPORTANCE_LOW))
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val stop = PendingIntent.getService(this, 1, Intent(this, TransferService::class.java).setAction("stop"), PendingIntent.FLAG_IMMUTABLE)
        startForeground(1, Notification.Builder(this, "transfers")
            .setSmallIcon(android.R.drawable.stat_sys_upload)
            .setContentTitle("Croc đang hoạt động")
            .setContentText("Giữ kết nối thiết bị, truyền dữ liệu hoặc chia sẻ màn hình")
            .setContentIntent(open).setOngoing(true)
            .addAction(Notification.Action.Builder(null, "Dừng", stop).build()).build())
    }
    override fun onStartCommand(intent: Intent?, flags: Int, id: Int): Int {
        if (intent?.action == "stop") { Thread({NativeBridge.stop()},"croc-stop").start(); stopSelf() }
        else {holdSessionResources();handler.removeCallbacks(monitor);handler.postDelayed(monitor,500)}
        return START_NOT_STICKY
    }
    override fun onDestroy(){handler.removeCallbacks(monitor);releaseSessionResources();super.onDestroy()}
    override fun onBind(intent: Intent?): IBinder? = null
}
