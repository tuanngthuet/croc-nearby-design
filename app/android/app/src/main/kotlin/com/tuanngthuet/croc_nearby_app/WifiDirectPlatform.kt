@file:Suppress("MissingPermission", "DEPRECATION")
package com.tuanngthuet.croc_nearby_app

import android.content.Context
import android.content.pm.ApplicationInfo
import android.net.wifi.p2p.*
import android.os.Looper
import org.json.JSONObject
import java.io.Closeable
import java.net.NetworkInterface
import java.util.concurrent.*
import java.util.concurrent.atomic.AtomicLong

/** OS P2P negotiation, separate from croc's authenticated data connection. */
class WifiDirectPlatform(private val context:Context):Closeable {
	private class ActionFailure(val reason:Int):IllegalStateException("Wi-Fi Direct rejected by Android ($reason)")
    private val manager=context.getSystemService(Context.WIFI_P2P_SERVICE) as? WifiP2pManager
    private val channel=manager?.initialize(context.applicationContext,Looper.getMainLooper(),null)
    private val session=AtomicLong(0)
    private val preferences=context.getSharedPreferences("croc-wifi-direct",Context.MODE_PRIVATE)
    @Volatile private var ownsGroup=false
    @Volatile private var expectedGroup:String?=null
    @Volatile private var expectedInterface:String?=null
    @Volatile private var discovering=false
    @Volatile private var connecting=false
    @Volatile private var status="unavailable"
    @Volatile private var prepared=CompletableFuture<String>()
    @Volatile private var activation=CompletableFuture<Unit>()
    @Volatile private var connectAccepted=CompletableFuture<Unit>()
    @Volatile private var readiness=CompletableFuture<String>()
    fun available():Boolean=status=="available"
    fun supported():Boolean=manager!=null && channel!=null && context.packageManager.hasSystemFeature(android.content.pm.PackageManager.FEATURE_WIFI_DIRECT)
    fun refreshState(){
        status=when {
            manager==null || channel==null || !context.packageManager.hasSystemFeature(android.content.pm.PackageManager.FEATURE_WIFI_DIRECT) -> "unavailable"
            android.os.Build.VERSION.SDK_INT>=33 && context.checkSelfPermission(android.Manifest.permission.NEARBY_WIFI_DEVICES)!=android.content.pm.PackageManager.PERMISSION_GRANTED -> "permission_denied"
            !(context.getSystemService(Context.WIFI_SERVICE) as android.net.wifi.WifiManager).isWifiEnabled -> "radio_off"
            android.os.Build.VERSION.SDK_INT<33 && context.checkSelfPermission(android.Manifest.permission.ACCESS_FINE_LOCATION)!=android.content.pm.PackageManager.PERMISSION_GRANTED -> "permission_denied"
            !(context.getSystemService(Context.LOCATION_SERVICE) as android.location.LocationManager).isLocationEnabled -> "location_off"
            else -> "available"
        }
        NativeBridge.wifiDirectState(status)
    }
    private fun action(start:(WifiP2pManager.ActionListener)->Unit){
        val done=CountDownLatch(1);var failure:Int?=null
        start(object:WifiP2pManager.ActionListener{
            override fun onSuccess(){done.countDown()}
            override fun onFailure(reason:Int){failure=reason;done.countDown()}
        })
        check(done.await(8,TimeUnit.SECONDS)){"Wi-Fi Direct operation timed out"}
        failure?.let{throw ActionFailure(it)}
    }
    private fun group():WifiP2pGroup?{
        val done=CountDownLatch(1);var result:WifiP2pGroup?=null
        manager!!.requestGroupInfo(channel!!){result=it;done.countDown()}
        check(done.await(5,TimeUnit.SECONDS)){"Wi-Fi Direct group query timed out"}
        return result
    }
    private fun localIP(group:WifiP2pGroup):String?=group.`interface`?.takeIf{it.isNotBlank()}?.let{NetworkInterface.getByName(it)}?.inetAddresses?.toList()?.firstOrNull{it is java.net.Inet4Address && it.isSiteLocalAddress}?.hostAddress
    private fun config(credentials:WifiDirectCredentials)=WifiP2pConfig.Builder()
        .setNetworkName(credentials.ssid).setPassphrase(credentials.password)
        .enablePersistentMode(false).build()
    private fun begin(id:Long){
        check(session.compareAndSet(0,id)){"Croc Wi-Fi Direct is busy"}
        readiness=CompletableFuture();prepared=CompletableFuture()
        activation=CompletableFuture();connectAccepted=CompletableFuture()
        val previous=group()
        val previousName=previous?.networkName
        if(previous!=null && !previousName.isNullOrBlank() && previousName==preferences.getString("owned_group",null)){
            expectedGroup=previousName;ownsGroup=true;stopGroup()
        }
        check(group()==null){"Wi-Fi Direct is already in use by another app"}
        expectedGroup=null;expectedInterface=null;ownsGroup=false
    }
    private fun rememberGroup(current:WifiP2pGroup,ssid:String){
        expectedGroup=ssid
        expectedInterface=current.`interface`
        // Only a reported SSID can identify a stale group after app restart.
        if(!current.networkName.isNullOrBlank())preferences.edit().putString("owned_group",current.networkName).commit()
    }
    @Synchronized private fun joinGroup(offer:String,id:Long):String {
        val value=JSONObject(offer)
        val credentials=WifiDirectCredentials(value.getString("ssid"),value.getString("psk"))
        try{
            begin(id)
            expectedGroup=credentials.ssid
            val result=JSONObject().put("device",offer).toString()
            val preparation=prepared;val completion=readiness
            val activate=activation;val accepted=connectAccepted
            preparation.complete("")
            Thread({
                try{
                    activate.get(110,TimeUnit.SECONDS)
                    synchronized(this@WifiDirectPlatform){
                        check(session.get()==id){"Wi-Fi Direct stopped before activation"}
                        connecting=true
                        action{manager!!.connect(channel!!,config(credentials),it)}
                        ownsGroup=true;accepted.complete(Unit)
                    }
                    val until=System.nanoTime()+TimeUnit.SECONDS.toNanos(65)
                    while(System.nanoTime()<until && session.get()==id){
                        val current=group()
                        if(current!=null && !current.isGroupOwner){
                            check(current.networkName.isNullOrBlank() || current.networkName==credentials.ssid){"Android joined a different Wi-Fi Direct group"}
                            synchronized(this@WifiDirectPlatform){
                                check(session.get()==id){"Wi-Fi Direct stopped"}
                                rememberGroup(current,credentials.ssid)
                            }
                            val ip=localIP(current)
                            if(ip!=null){
                                synchronized(this@WifiDirectPlatform){
                                    check(session.get()==id){"Wi-Fi Direct stopped"}
                                    connecting=false
                                    completion.complete(JSONObject().put("device",offer).put("ip",ip).toString())
                                }
                                android.util.Log.i("CrocWiFiDirect","Configured group client IPv4 ready")
                                return@Thread
                            }
                        }
                        Thread.sleep(200)
                    }
                    error("Wi-Fi Direct group join cancelled or timed out")
                }catch(e:Exception){
                    android.util.Log.w("CrocWiFiDirect","Group join: ${e.javaClass.simpleName}")
                    accepted.completeExceptionally(e);completion.completeExceptionally(e)
                }
            },"croc-p2p-join").start()
            return result
        }catch(e:Exception){if(session.get()==id)stop();throw e}
    }
    // Linux stations and Android P2P clients join our explicitly named group.
    // Credentials travel only over the PAKE-authenticated BLE channel.
    @Synchronized private fun hostGroup(id:Long):String{
        try{
            begin(id)
            val configured=WifiDirectCredentials.generate()
            expectedGroup=configured.ssid
            action{manager!!.createGroup(channel!!,config(configured),it)}
            ownsGroup=true
            val until=System.nanoTime()+TimeUnit.SECONDS.toNanos(15)
            while(System.nanoTime()<until && session.get()==id){
                val current=group();val ip=current?.let{localIP(it)}
                if(current!=null && current.isGroupOwner){
                    expectedInterface=current.`interface`
                    if(!current.networkName.isNullOrBlank())expectedGroup=current.networkName
                    val credentials=configured.observed(current.networkName,current.passphrase)
                    rememberGroup(current,credentials.ssid)
                    if(ip!=null){
                        val offer=JSONObject().put("ssid",credentials.ssid).put("psk",credentials.password).toString()
                        val result=JSONObject().put("device",offer).put("ip",ip).toString()
                        prepared.complete("");connectAccepted.complete(Unit);readiness.complete(result)
                        android.util.Log.i("CrocWiFiDirect","Configured group owner IPv4 ready")
                        return result
                    }
                }
                Thread.sleep(200)
            }
            error("Android autonomous group did not become ready")
        }catch(e:Exception){if(session.get()==id)stop();throw e}
    }
    fun perform(req:JSONObject):String{
        check(manager!=null && channel!=null){"Wi-Fi Direct is not supported"}
        val operation=req.getString("operation")
        if(operation in listOf("wifi_direct_hint","wifi_direct_prepare","wifi_direct_join")){
            refreshState()
            check(status=="available"){when(status){
                "radio_off" -> "Bật Wi-Fi để dùng Wi-Fi Direct; không cần kết nối router."
                "location_off" -> "Bật Vị trí để Android tìm thiết bị Wi-Fi Direct."
                "permission_denied" -> "Cấp quyền Thiết bị lân cận cho Croc để dùng Wi-Fi Direct."
                else -> "Wi-Fi Direct chưa sẵn sàng trên thiết bị này."
            }}
        }
        android.util.Log.i("CrocWiFiDirect",operation)
        return when(operation){
            "wifi_direct_hint" -> "{\"g\":true}"
            "wifi_direct_prepare" -> hostGroup(req.getLong("id"))
            "wifi_direct_prepared" -> prepared.get(55,TimeUnit.SECONDS)
            "wifi_direct_activate" -> {activation.complete(Unit);connectAccepted.get(15,TimeUnit.SECONDS);""}
            "wifi_direct_ready" -> {activation.complete(Unit);readiness.get(110,TimeUnit.SECONDS)}
            "wifi_direct_join" -> joinGroup(req.getString("endpoint"),req.getLong("id"))
            "wifi_direct_stop" -> {stop();""}
            else -> error("Unsupported Wi-Fi Direct operation")
        }
    }
    @Synchronized fun cancel(id:Long){if(session.get()==id)stop()}
    fun resetFixture(expectedSSID:String){
        check(context.applicationInfo.flags and ApplicationInfo.FLAG_DEBUGGABLE!=0){"Test recovery is disabled"}
        val current=group() ?: return
        check(current.isGroupOwner && current.networkName==expectedSSID && current.clientList.isEmpty()){"The active P2P group is not the specified empty test fixture"}
        expectedGroup=expectedSSID;ownsGroup=true;stopGroup()
    }
    private fun stopGroup(){
        if(!ownsGroup)return
        val current=group()
        if(current==null){ownsGroup=false;preferences.edit().remove("owned_group").apply();return}
        if(expectedGroup!=null && current.networkName!=expectedGroup && !(current.networkName.isNullOrBlank() && expectedInterface!=null && current.`interface`==expectedInterface)){ownsGroup=false;preferences.edit().remove("owned_group").apply();return}
        val done=CountDownLatch(1);var failure:Int?=null
        manager!!.removeGroup(channel!!,object:WifiP2pManager.ActionListener{
            override fun onSuccess(){ownsGroup=false;preferences.edit().remove("owned_group").apply();done.countDown()}
            override fun onFailure(reason:Int){failure=reason;done.countDown()}
        })
        check(done.await(5,TimeUnit.SECONDS)){"Wi-Fi Direct group removal timed out"}
        check(failure==null){"Wi-Fi Direct group removal failed ($failure)"}
        val until=System.nanoTime()+TimeUnit.SECONDS.toNanos(3)
        while(group()!=null && System.nanoTime()<until)Thread.sleep(100)
    }
    @Synchronized private fun stop(){
        session.set(0)
        prepared.completeExceptionally(CancellationException("Wi-Fi Direct stopped"))
        activation.completeExceptionally(CancellationException("Wi-Fi Direct stopped"))
        connectAccepted.completeExceptionally(CancellationException("Wi-Fi Direct stopped"))
        readiness.completeExceptionally(CancellationException("Wi-Fi Direct stopped"))
        if(connecting){connecting=false;try{action{manager!!.cancelConnect(channel!!,it)}}catch(e:Exception){android.util.Log.w("CrocWiFiDirect","Cancel: ${e.message}")}}
        try{stopGroup()}catch(e:Exception){android.util.Log.w("CrocWiFiDirect","Cleanup: ${e.message}")}
        if(discovering){discovering=false;try{manager?.stopPeerDiscovery(channel,null)}catch(_:Exception){}}
    }
    override fun close(){
        if(Looper.myLooper()==Looper.getMainLooper())Thread({stop();channel?.close()},"croc-p2p-cleanup").start()
        else {stop();channel?.close()}
    }
}
