package com.tuanngthuet.croc_nearby_app

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.wifi.WifiManager
import android.os.Handler
import android.os.Looper
import org.json.JSONArray
import org.json.JSONObject
import java.net.Inet4Address
import java.net.NetworkInterface

/** Android owns network metadata and the Wi-Fi receive lock, never UDP sockets. */
class DiscoveryNetworks(context: Context) : AutoCloseable {
    private val connectivity = context.getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
    private val wifi = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as WifiManager
    private val handler = Handler(Looper.getMainLooper())
    private var lock: WifiManager.MulticastLock? = null
    private var active = false
    private var published: String? = null
    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) { handler.post { refresh() } }
        override fun onLost(network: Network) { handler.post { refresh() } }
        override fun onLinkPropertiesChanged(network: Network, properties: LinkProperties) { handler.post { refresh() } }
    }
    private val refreshTask = object : Runnable {
        override fun run() {
            if (!active) return
            refresh()
            // P2P interfaces are not always exposed as ConnectivityManager Networks.
            handler.postDelayed(this, 2000)
        }
    }

    fun start() {
        if (active) { refresh(); return }
        val receiveLock = wifi.createMulticastLock("croc-discovery").apply {
            setReferenceCounted(false)
            acquire()
        }
        try {
            connectivity.registerNetworkCallback(NetworkRequest.Builder()
                .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
                .addTransportType(NetworkCapabilities.TRANSPORT_ETHERNET).build(), callback)
        } catch (e: Exception) {
            receiveLock.release()
            throw e
        }
        lock = receiveLock
        active = true
        refreshTask.run()
    }

    fun refresh() {
        if (!active) return
        try {
            val localNames = connectivity.allNetworks.mapNotNull { network ->
                val caps = connectivity.getNetworkCapabilities(network)
                if (caps?.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) == true ||
                    caps?.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) == true)
                    connectivity.getLinkProperties(network)?.interfaceName else null
            }.toSet()
            val interfaces = NetworkInterface.getNetworkInterfaces()?.toList().orEmpty()
                .filter { it.isUp && !it.isLoopback && it.supportsMulticast() &&
                    (it.name in localNames || it.name.startsWith("p2p")) }
                .sortedBy { it.index }
            val result = JSONArray()
            for (iface in interfaces) {
                val address = iface.inetAddresses.toList().filterIsInstance<Inet4Address>().firstOrNull() ?: continue
                if (iface.index <= 0) continue
                result.put(JSONObject().put("index", iface.index).put("name", iface.name).put("address", address.hostAddress))
            }
            val json = result.toString()
            if (published != json) {
                NativeBridge.discoveryNetworks(json)
                published = json
                android.util.Log.i("CrocDiscovery", "Multicast interfaces: $json")
            }
        } catch (e: Exception) {
            android.util.Log.e("CrocDiscovery", "Cannot read Android network interfaces", e)
            if (published != "[]") { NativeBridge.discoveryNetworks("[]"); published = "[]" }
        }
    }

    override fun close() {
        if (!active) return
        active = false
        handler.removeCallbacks(refreshTask)
        connectivity.unregisterNetworkCallback(callback)
        NativeBridge.discoveryNetworks("[]")
        published = null
        lock?.release()
        lock = null
    }
}
