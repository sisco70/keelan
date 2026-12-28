package net.guarnie.keesync.net

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import java.net.Inet4Address
import java.net.InetAddress

/**
 * Zero-permission, zero-battery LAN detector.
 * Checks TRANSPORT_WIFI + optional IPv4 CIDR match on LinkProperties.
 * Never requests ACCESS_FINE_LOCATION / SSID.
 */
object LanDetector {

    fun isOnHomeLan(context: Context, expectedSubnetCidr: String): Boolean {
        val cm = context.getSystemService(ConnectivityManager::class.java) ?: return false
        val activeNetwork = cm.activeNetwork ?: return false
        val caps = cm.getNetworkCapabilities(activeNetwork) ?: return false

        // Strictly Wi-Fi only: cellular (4G/5G) returns false immediately with 0 network I/O.
        if (!caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) {
            return false
        }

        val cidr = expectedSubnetCidr.trim()
        if (cidr.isEmpty()) {
            return true
        }

        val linkProps = cm.getLinkProperties(activeNetwork) ?: return false
        return linkProps.linkAddresses.any { linkAddr ->
            val addr = linkAddr.address
            addr is Inet4Address && matchesCidr(addr, cidr)
        }
    }

    private fun matchesCidr(address: Inet4Address, cidr: String): Boolean {
        val parts = cidr.split("/")
        if (parts.size != 2) return true
        val prefixLen = parts[1].toIntOrNull() ?: return true
        if (prefixLen !in 0..32) return true

        val networkAddr = runCatching { InetAddress.getByName(parts[0]) as? Inet4Address }.getOrNull()
            ?: return true

        val addrInt = ipv4ToInt(address.address)
        val netInt = ipv4ToInt(networkAddr.address)
        val mask = if (prefixLen == 0) 0 else -1 shl (32 - prefixLen)
        return (addrInt and mask) == (netInt and mask)
    }

    private fun ipv4ToInt(bytes: ByteArray): Int =
        ((bytes[0].toInt() and 0xFF) shl 24) or
            ((bytes[1].toInt() and 0xFF) shl 16) or
            ((bytes[2].toInt() and 0xFF) shl 8) or
            (bytes[3].toInt() and 0xFF)
}
