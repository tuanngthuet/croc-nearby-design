package com.tuanngthuet.croc_nearby_app

import java.security.SecureRandom

/** Credentials for an explicitly configured Android group, never OS device names. */
internal class WifiDirectCredentials(val ssid:String,val password:String) {
    init {
        require(validSSID(ssid)){"Invalid Wi-Fi Direct SSID"}
        require(password.length in 8..63 && password.all{it.code in 32..126}){"Invalid Wi-Fi Direct passphrase"}
    }
    // Do not expose the password through logs, exceptions, or data-class toString.
    override fun toString()="WifiDirectCredentials(<redacted>)"
    fun observed(ssid:String?,password:String?):WifiDirectCredentials {
        // We supplied these values to createGroup(config). OEMs may temporarily
        // omit them from requestGroupInfo; use the configured values, never "".
        val name=ssid?.takeIf{it.isNotBlank()} ?: this.ssid
        val secret=password?.takeIf{it.isNotBlank()} ?: run {
            require(name==this.ssid){"Android changed the group SSID without returning its credentials"}
            this.password
        }
        return WifiDirectCredentials(name,secret)
    }
    companion object {
        fun validSSID(value:String)=value.toByteArray(Charsets.UTF_8).size in 9..32 &&
            Regex("DIRECT-[a-zA-Z0-9]{2}.*",RegexOption.DOT_MATCHES_ALL).matches(value) &&
            value.none{it=='\u0000' || it=='\r' || it=='\n'}
        fun generate():WifiDirectCredentials {
            val random=SecureRandom()
            val alphabet="ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
            fun token(size:Int)=(1..size).map{alphabet[random.nextInt(alphabet.length)]}.joinToString("")
            return WifiDirectCredentials("DIRECT-${token(2)}-Croc-${token(8)}",token(32))
        }
    }
}
