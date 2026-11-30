@file:Suppress("DEPRECATION", "MissingPermission")
package com.tuanngthuet.croc_nearby_app

import android.bluetooth.*
import android.bluetooth.le.*
import android.content.*
import android.net.LocalSocket
import android.net.LocalSocketAddress
import android.os.ParcelUuid
import org.json.JSONObject
import java.io.Closeable
import java.util.UUID
import java.util.concurrent.*
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong

/** Adapts native Bluetooth byte streams to private Unix sockets. Only croc
 * opens TLS and chooses file routes; Flutter never transports Bluetooth data. */
class BluetoothPlatform(private val context:Context):Closeable {
    companion object {
        val SERVICE=UUID.fromString("c0de0001-7b4a-48f9-9c2d-8f0a4b1e0101")
        val META=UUID.fromString("c0de0011-7b4a-48f9-9c2d-8f0a4b1e0101")
        val RX=UUID.fromString("c0de0012-7b4a-48f9-9c2d-8f0a4b1e0101")
        val TX=UUID.fromString("c0de0013-7b4a-48f9-9c2d-8f0a4b1e0101")
    }
    private val adapter=(context.getSystemService(Context.BLUETOOTH_SERVICE) as BluetoothManager).adapter
    private val running=AtomicBoolean(true)
    private val executor=Executors.newFixedThreadPool(6)
    private val connections=ConcurrentHashMap<Long,Closeable>()
    private var server:BluetoothGattServer?=null
    @Volatile private var pendingService:Pair<BluetoothGattService,CompletableFuture<Int>>?=null
    private var advertise:AdvertiseCallback?=null
    @Volatile private var scan:ScanCallback?=null
    @Volatile private var scanRunning=false
    @Volatile private var advertisingActive=false
    @Volatile private var scanRetryAt=0L
    @Volatile private var serverStream:ServerStream?=null
    fun diagnostics():Map<String,Any?> {
        val s=serverStream
        return mapOf("frame_size" to s?.frameSize,"incoming_queue" to s?.incoming?.size,"outgoing_queue" to s?.outgoing?.size,
            "rx" to s?.received?.get(),"written_to_go" to s?.written?.get(),"read_from_go" to s?.read?.get(),"tx" to s?.transmitted?.get(),"closed" to s?.closed?.get())
    }
    private var controlPath=""
    @Volatile private var metadata=ByteArray(0)
    private val metadataLock=Any()
    private val lastObserved=ConcurrentHashMap<String,Long>()
    private val identities=IdentityStore(context)
    private val wifiDirect=WifiDirectPlatform(context)
    private val radio=object:BroadcastReceiver(){override fun onReceive(c:Context,i:Intent){
        if(i.action==BluetoothAdapter.ACTION_STATE_CHANGED && i.getIntExtra(BluetoothAdapter.EXTRA_STATE,0)!=BluetoothAdapter.STATE_ON)stopNearby()
        refreshState()
    }}
    init {
        context.registerReceiver(radio,IntentFilter(BluetoothAdapter.ACTION_STATE_CHANGED).apply{
            addAction(android.net.wifi.WifiManager.WIFI_STATE_CHANGED_ACTION)
            addAction(android.location.LocationManager.MODE_CHANGED_ACTION)
            addAction(android.net.wifi.p2p.WifiP2pManager.WIFI_P2P_STATE_CHANGED_ACTION)
        })
        Thread({
            while(running.get()) {
                updateScanPause()
                val raw=NativeBridge.platformPoll()
                if(raw=="null"){Thread.sleep(25);continue}
                val req=JSONObject(raw)
                if(req.optString("operation")=="cancel"){connections.remove(req.getLong("id"))?.close();wifiDirect.cancel(req.getLong("id"));continue}
                executor.execute{execute(req)}
            }
        },"croc-platform").start()
        refreshState()
    }
    fun refreshState(){
        wifiDirect.refreshState()
        synchronized(metadataLock){if(metadata.isNotEmpty())try{metadata=JSONObject(String(metadata,Charsets.UTF_8)).put("p2p",wifiDirect.supported()).toString().toByteArray(Charsets.UTF_8)}catch(_:Exception){}}
        val state=try{
            if(adapter==null)"unavailable"
            else if(android.os.Build.VERSION.SDK_INT>=31 && listOf(android.Manifest.permission.BLUETOOTH_SCAN,android.Manifest.permission.BLUETOOTH_CONNECT,android.Manifest.permission.BLUETOOTH_ADVERTISE).any{context.checkSelfPermission(it)!=android.content.pm.PackageManager.PERMISSION_GRANTED})"permission_denied"
            else if(!adapter.isEnabled)"radio_off"
            else {adapter.bondedDevices;"available"}
        }catch(_:SecurityException){"permission_denied"}
        NativeBridge.bluetoothState(state)
    }
    private fun execute(req:JSONObject) {
        val id=req.getLong("id")
        try {
            val value=when(req.getString("operation")) {
                "identity_load" -> identities.load(req.getString("name"))
                "identity_save" -> {identities.save(req.getString("name"),req.getString("token"));""}
                "ble_start" -> startNearby(req.getString("path"),req.getString("token"),req.getString("name"))
                "ble_stop" -> {stopNearby();""}
                "wifi_direct_hint", "wifi_direct_activate", "wifi_direct_prepared", "wifi_direct_prepare", "wifi_direct_ready", "wifi_direct_join", "wifi_direct_stop" -> wifiDirect.perform(req)
                "gatt_dial" -> {
                    android.util.Log.i("CrocBluetooth","Opening control GATT to ${req.getString("endpoint")}")
                    val gatt=GattLink(adapter.getRemoteDevice(req.getString("endpoint")))
                    connections[id]=gatt
                    gatt.connect()
                    gatt.openStream();val local=local(req.getString("path"))
                    android.util.Log.i("CrocBluetooth","Control GATT ready")
                    executor.execute{try{gatt.pipe(local)}catch(_:Exception){}finally{local.close();gatt.close();connections.remove(id)}}
                    ""
                }
                else -> error("Unknown native operation")
            }
            NativeBridge.platformReply(JSONObject().put("id",id).put("value",value).toString())
        }catch(e:Exception){
            if(req.optString("operation")=="gatt_dial")android.util.Log.w("CrocBluetooth","Control GATT failed: ${e.javaClass.simpleName}: ${e.message}")
            if(req.optString("operation").startsWith("wifi_direct_"))android.util.Log.w("CrocWiFiDirect","${req.optString("operation")}: ${e.javaClass.simpleName}: ${e.message}")
            connections.remove(id)?.close()
            val reply=JSONObject().put("id",id).put("error",e.message ?: "Bluetooth unavailable")
            if(e is TimeoutException)reply.put("error_code","route_timeout")
            NativeBridge.platformReply(reply.toString())
        }
    }
    private fun local(path:String)=LocalSocket().apply{connect(LocalSocketAddress(path,LocalSocketAddress.Namespace.FILESYSTEM))}
    private fun closeLocal(socket:LocalSocket){try{socket.shutdownInput()}catch(_:Exception){};try{socket.shutdownOutput()}catch(_:Exception){};try{socket.close()}catch(_:Exception){}}
    private data class GattEvent(val kind:String,val status:Int,val bytes:ByteArray=ByteArray(0))
    private inner class GattLink(private val device:BluetoothDevice):Closeable {
        private val events=ArrayBlockingQueue<GattEvent>(32)
        private var gatt:BluetoothGatt?=null
        private val closed=AtomicBoolean(false)
        private var mtu=23
        private var frameSize=GattFraming.LEGACY
        private val callback=object:BluetoothGattCallback(){
            override fun onConnectionStateChange(g:BluetoothGatt,status:Int,state:Int){events.offer(GattEvent(if(state==BluetoothProfile.STATE_CONNECTED)"connected" else "closed",status))}
            override fun onMtuChanged(g:BluetoothGatt,value:Int,status:Int){if(status==BluetoothGatt.GATT_SUCCESS)mtu=value;events.offer(GattEvent("mtu",BluetoothGatt.GATT_SUCCESS))}
            override fun onServicesDiscovered(g:BluetoothGatt,status:Int){events.offer(GattEvent("services",status))}
            override fun onCharacteristicRead(g:BluetoothGatt,c:BluetoothGattCharacteristic,status:Int){events.offer(GattEvent("read",status,c.value?.clone() ?: ByteArray(0)))}
            override fun onCharacteristicWrite(g:BluetoothGatt,c:BluetoothGattCharacteristic,status:Int){events.offer(GattEvent("write",status))}
        }
        private fun await(kind:String,timeoutSeconds:Long=8):ByteArray {
            val deadline=System.nanoTime()+TimeUnit.SECONDS.toNanos(timeoutSeconds)
            while(true){
                val remaining=deadline-System.nanoTime()
                val event=if(remaining>0)events.poll(remaining,TimeUnit.NANOSECONDS) else null
                if(event==null)throw TimeoutException("Bluetooth GATT $kind timed out")
                // Some stacks report an unsolicited MTU update after setup.
                if(event.kind=="mtu" && kind!="mtu")continue
                check(event.kind==kind && event.status==BluetoothGatt.GATT_SUCCESS){"Bluetooth GATT ${event.kind}: ${event.status}"}
                return event.bytes
            }
        }
        fun connect(){
            gatt=device.connectGatt(context,false,callback,BluetoothDevice.TRANSPORT_LE)
            await("connected",30)
            gatt!!.requestConnectionPriority(BluetoothGatt.CONNECTION_PRIORITY_HIGH)
            // BlueZ can initiate MTU exchange before onConnected. Android 12
            // queues its own service discovery at the same time; sending our
            // MTU request first can consume an unsolicited callback and lose
            // the discovery completion behind the pending ATT command.
            check(gatt!!.discoverServices());await("services",12)
            if(mtu==23 && gatt!!.requestMtu(247))await("mtu")
        }
        fun openStream(){
            val peer=JSONObject(String(read(META),Charsets.UTF_8)).optInt("gatt_frame",0)
            val open=if(peer>=GattFraming.LEGACY){frameSize=minOf(GattFraming.limit(mtu),peer,GattFraming.CONTROL);GattFraming.open(frameSize)}else byteArrayOf(1)
            write(open)
            android.util.Log.i("CrocBluetooth","Control framing ATT_MTU=$mtu frame=$frameSize")
        }
        fun read(uuid:UUID):ByteArray {val c=gatt!!.getService(SERVICE)?.getCharacteristic(uuid) ?: error("Missing Croc GATT characteristic");check(gatt!!.readCharacteristic(c));return await("read")}
        fun write(data:ByteArray){val c=gatt!!.getService(SERVICE)?.getCharacteristic(RX) ?: error("Missing Croc GATT RX");c.value=data;c.writeType=BluetoothGattCharacteristic.WRITE_TYPE_DEFAULT;check(gatt!!.writeCharacteristic(c));await("write")}
        fun pipe(local:LocalSocket) {
            val data=ByteArray(frameSize-1)
            var idlePause=20L
            while(!closed.get()) {
                val available=local.inputStream.available()
                if(available>0){val n=local.inputStream.read(data,0,minOf(data.size,available));if(n<0)break;write(byteArrayOf(2)+data.copyOf(n))}
                val packet=read(TX)
                check(packet.isNotEmpty() && packet.size<=frameSize){"Invalid GATT frame"}
                when(packet[0].toInt()){2->local.outputStream.write(packet,1,packet.size-1);3->return;4->{};else->error("Invalid GATT frame")}
                if(!NativeBridge.transferActive())break
                if(available==0 && packet[0].toInt()==4){
                    Thread.sleep(idlePause)
                    idlePause=minOf(500L,idlePause*2)
                }else idlePause=20L
            }
        }
        override fun close(){if(closed.compareAndSet(false,true)){try{gatt?.disconnect()}catch(_:Exception){};gatt?.close()}}
    }

    private inner class ServerStream(val device:BluetoothDevice,val frameSize:Int):Closeable {
        val socket=local(controlPath)
        val outgoing=ArrayBlockingQueue<ByteArray>(16)
        val incoming=ArrayBlockingQueue<ByteArray>(16)
        val closed=AtomicBoolean(false)
        val received=AtomicLong(0);val written=AtomicLong(0);val read=AtomicLong(0);val transmitted=AtomicLong(0)
        init {
            executor.execute{try{val bytes=ByteArray(frameSize-1);while(!closed.get()){val n=socket.inputStream.read(bytes);if(n<0)break;read.addAndGet(n.toLong());outgoing.put(byteArrayOf(2)+bytes.copyOf(n))}}catch(e:Exception){android.util.Log.w("CrocBluetooth","GATT outgoing stopped: ${e.javaClass.simpleName}")}finally{close()}}
            executor.execute{try{while(!closed.get()){val bytes=incoming.poll(1,TimeUnit.SECONDS) ?: continue;socket.outputStream.write(bytes);written.addAndGet(bytes.size.toLong())}}catch(e:Exception){android.util.Log.w("CrocBluetooth","GATT incoming stopped: ${e.javaClass.simpleName}");close()}}
        }
        override fun close(){if(closed.compareAndSet(false,true))closeLocal(socket)}
    }
    private val peerMtus=ConcurrentHashMap<String,Int>()
    private val serverCallback=object:BluetoothGattServerCallback(){
        override fun onMtuChanged(device:BluetoothDevice,mtu:Int){peerMtus[device.address]=mtu}
        override fun onServiceAdded(status:Int,service:BluetoothGattService){
            val pending=pendingService
            if(pending!=null && pending.first===service){
                android.util.Log.i("CrocBluetooth","GATT service registration status=$status")
                if(context.applicationInfo.flags and android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE!=0)android.util.Log.i("CrocBluetooth","GATT registered handles="+service.characteristics.joinToString { "${it.uuid}:${it.instanceId}" })
                pending.second.complete(status)
            }
        }
        override fun onConnectionStateChange(device:BluetoothDevice,status:Int,newState:Int){if(context.applicationInfo.flags and android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE!=0)android.util.Log.i("CrocBluetooth","GATT connection state=$newState status=$status stream=${serverStream!=null}");if(newState==BluetoothProfile.STATE_DISCONNECTED)peerMtus.remove(device.address);if(newState==BluetoothProfile.STATE_DISCONNECTED && serverStream?.device?.address==device.address){serverStream?.close();serverStream=null}}
        override fun onCharacteristicReadRequest(device:BluetoothDevice,id:Int,offset:Int,c:BluetoothGattCharacteristic){
            if(context.applicationInfo.flags and android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE!=0 && c.uuid==TX)android.util.Log.i("CrocBluetooth","GATT TX read handle=${c.instanceId} offset=$offset stream=${serverStream!=null}")
            val data=if(c.uuid==META)metadata else if(c.uuid==TX){val s=serverStream;if(s==null || s.device.address!=device.address)byteArrayOf(3) else s.outgoing.poll() ?: byteArrayOf((if(s.closed.get())3 else 4).toByte())}else ByteArray(0)
            if(c.uuid==TX && data.firstOrNull()==2.toByte())serverStream?.transmitted?.addAndGet((data.size-1).toLong())
            if(offset>data.size)server?.sendResponse(device,id,BluetoothGatt.GATT_INVALID_OFFSET,offset,null)
            // The Android Bluetooth stack applies the negotiated ATT MTU.
            // A fixed 22-byte slice looks like a complete short read when
            // BlueZ negotiates a larger MTU and truncates the metadata JSON.
            else server?.sendResponse(device,id,BluetoothGatt.GATT_SUCCESS,offset,data.copyOfRange(offset,data.size))
        }
        override fun onCharacteristicWriteRequest(device:BluetoothDevice,id:Int,c:BluetoothGattCharacteristic,prepared:Boolean,response:Boolean,offset:Int,value:ByteArray){
            var status=BluetoothGatt.GATT_FAILURE
            if(context.applicationInfo.flags and android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE!=0)android.util.Log.i("CrocBluetooth","GATT write uuid=${c.uuid} opcode=${value.firstOrNull()} size=${value.size} offset=$offset prepared=$prepared response=$response")
            try {
                if(c.uuid==RX && !prepared && offset==0 && value.isNotEmpty() && value.size<=GattFraming.limit(peerMtus[device.address] ?: 23)) {
                    when(value[0].toInt()) {
                        1 -> {val size=GattFraming.offered(value,peerMtus[device.address] ?: 23);serverStream?.close();serverStream=ServerStream(device,size);android.util.Log.i("CrocBluetooth","Incoming control frame=$size");status=BluetoothGatt.GATT_SUCCESS}
                        2 -> {val s=serverStream;if(value.size>1 && s!=null && value.size<=s.frameSize && s.device.address==device.address && s.incoming.offer(value.copyOfRange(1,value.size))){s.received.addAndGet((value.size-1).toLong());status=BluetoothGatt.GATT_SUCCESS}}
                        3 -> {if(serverStream?.device?.address==device.address){serverStream?.close();serverStream=null};status=BluetoothGatt.GATT_SUCCESS}
                    }
                }
            }catch(e:Exception){android.util.Log.w("CrocBluetooth","GATT callback failed: ${e.javaClass.simpleName}: ${e.message}")}
            if(status!=BluetoothGatt.GATT_SUCCESS)android.util.Log.w("CrocBluetooth","GATT frame rejected: opcode=${value.firstOrNull()} queued=${serverStream?.incoming?.size}")
            if(response)server?.sendResponse(device,id,status,0,null)
        }
    }
    @Synchronized private fun startNearby(path:String,token:String,name:String):String {
        stopNearby();controlPath=path;synchronized(metadataLock){metadata=JSONObject().put("token",token).put("name",name).put("p2p",wifiDirect.supported()).put("gatt_frame",GattFraming.CONTROL).toString().toByteArray(Charsets.UTF_8)}
        val manager=context.getSystemService(Context.BLUETOOTH_SERVICE) as BluetoothManager
        server=manager.openGattServer(context,serverCallback)
        val service=BluetoothGattService(SERVICE,BluetoothGattService.SERVICE_TYPE_PRIMARY)
        service.addCharacteristic(BluetoothGattCharacteristic(META,BluetoothGattCharacteristic.PROPERTY_READ,BluetoothGattCharacteristic.PERMISSION_READ))
        service.addCharacteristic(BluetoothGattCharacteristic(RX,BluetoothGattCharacteristic.PROPERTY_WRITE,BluetoothGattCharacteristic.PERMISSION_WRITE))
        service.addCharacteristic(BluetoothGattCharacteristic(TX,BluetoothGattCharacteristic.PROPERTY_READ,BluetoothGattCharacteristic.PERMISSION_READ))
        val serviceReady=CompletableFuture<Int>()
        pendingService=service to serviceReady
        try{
            check(server?.addService(service)==true){"Cannot register GATT"}
            check(serviceReady.get(8,TimeUnit.SECONDS)==BluetoothGatt.GATT_SUCCESS){"Android rejected the GATT service"}
        }finally{pendingService=null}
        val advertising=CountDownLatch(1)
        val callback=object:AdvertiseCallback(){
            override fun onStartSuccess(settings:AdvertiseSettings){if(advertise!==this)return;advertisingActive=true;advertising.countDown();publishSessionState()}
            override fun onStartFailure(code:Int){if(advertise!==this)return;advertisingActive=false;advertising.countDown();publishSessionState();android.util.Log.w("CrocBluetooth","BLE advertise failed: $code")}
        }
        advertise=callback
        val beacon=BleAdvertisement.encode(token,wifiDirect.supported())
        val data=AdvertiseData.Builder().addServiceData(ParcelUuid(SERVICE),beacon).build()
        // Android only exposes the system's local name. A long name is optional
        // and must never prevent the required 31-byte beacon from advertising.
        val includeName=try{(adapter.name ?: "").toByteArray(Charsets.UTF_8).size<=26}catch(_:SecurityException){false}
        val response=AdvertiseData.Builder().setIncludeDeviceName(includeName).build()
        adapter.bluetoothLeAdvertiser?.startAdvertising(AdvertiseSettings.Builder()
            .setAdvertiseMode(AdvertiseSettings.ADVERTISE_MODE_BALANCED).setConnectable(true).build(),data,response,callback)
        advertising.await(3,TimeUnit.SECONDS)
        val scanner=object:ScanCallback(){
            override fun onScanResult(type:Int,result:ScanResult){
                if(NativeBridge.transferActive())return
                val record=result.scanRecord ?: return
                val peer=BleAdvertisement.decode(record.getServiceData(ParcelUuid(SERVICE))) ?: return
                val now=android.os.SystemClock.elapsedRealtime()
                val address=result.device.address
                if(now-(lastObserved[address] ?: -10_000L)<1000)return
                lastObserved[address]=now
                lastObserved.entries.removeIf{now-it.value>30_000}
                val name=record.deviceName ?: try{result.device.name}catch(_:SecurityException){null} ?: ""
                NativeBridge.observeBLE(JSONObject().put("token",peer.token).put("name",name)
                    .put("p2p",peer.wifiDirect).put("address",address).toString())
            }
            override fun onScanFailed(code:Int){
                if(scan!==this)return
                scanRunning=false
                scanRetryAt=android.os.SystemClock.elapsedRealtime()+if(code==6)35_000 else 10_000
                publishSessionState()
                android.util.Log.w("CrocBluetooth","BLE scan failed: $code; retry is delayed")
            }
        }
        scan=scanner
        startScan(scanner)
        publishSessionState()
        return sessionState()
    }
    private fun sessionState()=when{
        advertisingActive && scanRunning -> "available"
        advertisingActive -> "advertise_only"
        scanRunning -> "scan_only"
        else -> "unavailable"
    }
    private fun publishSessionState(){NativeBridge.bleSessionState(sessionState())}
    private fun startScan(scanner:ScanCallback){
        if(android.os.SystemClock.elapsedRealtime()<scanRetryAt)return
        // Android throttles apps that restart scans more than five times in
        // thirty seconds. Control/P2P cancellation must not trigger that loop.
        scanRetryAt=android.os.SystemClock.elapsedRealtime()+7500
        scanRunning=true
        try{
            val reader=adapter.bluetoothLeScanner ?: error("BLE scanner unavailable")
            // Some Android 12 controllers intermittently drop BlueZ's
            // service-data advertisements in their offloaded UUID filter.
            // Still decode and strictly validate our private UUID/version in
            // onScanResult; do not open GATT for unrelated advertisements.
            reader.startScan(emptyList(),
                ScanSettings.Builder().setScanMode(ScanSettings.SCAN_MODE_BALANCED).build(),scanner)
        }catch(e:Exception){scanRunning=false;android.util.Log.w("CrocBluetooth","BLE scan start failed: ${e.javaClass.simpleName}")}
        publishSessionState()
    }
    @Synchronized private fun updateScanPause(){
        val scanner=scan ?: return
        val pause=NativeBridge.transferActive()
        try{
            if(pause && scanRunning){adapter.bluetoothLeScanner?.stopScan(scanner);scanRunning=false;publishSessionState()}
            else if(!pause && !scanRunning)startScan(scanner)
        }catch(_:Exception){}
    }
    @Synchronized private fun stopNearby(){
        pendingService?.second?.completeExceptionally(CancellationException("Nearby stopped"));pendingService=null
        try{scan?.let{adapter.bluetoothLeScanner?.stopScan(it)};advertise?.let{adapter.bluetoothLeAdvertiser?.stopAdvertising(it)}}catch(_:Exception){}
        scan=null;scanRunning=false;advertisingActive=false;advertise=null;serverStream?.close();serverStream=null;server?.close();server=null;peerMtus.clear()
        NativeBridge.bleSessionState("unavailable")
    }
    override fun close(){running.set(false);wifiDirect.close();stopNearby();connections.values.forEach{it.close()};connections.clear();executor.shutdownNow();context.unregisterReceiver(radio)}
}
