package com.tuanngthuet.croc_nearby_app

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** The AES key remains in Android Keystore. Only the encrypted identity is
 * persisted in app-private preferences; plaintext never enters Flutter. */
class IdentityStore(context:Context) {
    private val preferences=context.getSharedPreferences("croc-identities",Context.MODE_PRIVATE)
    private val store=KeyStore.getInstance("AndroidKeyStore").apply{load(null)}
    private fun key(name:String):SecretKey {
        val alias="croc-nearby-$name"
        (store.getKey(alias,null) as? SecretKey)?.let{return it}
        val generator=KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES,"AndroidKeyStore")
        generator.init(KeyGenParameterSpec.Builder(alias,KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build())
        return generator.generateKey()
    }
    @Synchronized fun load(name:String):String {
        val value=preferences.getString(name,null) ?: return "not_found"
        val sealed=Base64.decode(value,Base64.NO_WRAP)
        require(sealed.size>=28){"Invalid encrypted identity"}
        val cipher=Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE,key(name),GCMParameterSpec(128,sealed.copyOfRange(0,12)))
        cipher.updateAAD(name.toByteArray(Charsets.UTF_8))
        return Base64.encodeToString(cipher.doFinal(sealed,12,sealed.size-12),Base64.NO_WRAP)
    }
    @Synchronized fun save(name:String,value:String) {
        val cipher=Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE,key(name));cipher.updateAAD(name.toByteArray(Charsets.UTF_8))
        val sealed=cipher.iv+cipher.doFinal(Base64.decode(value,Base64.NO_WRAP))
        check(preferences.edit().putString(name,Base64.encodeToString(sealed,Base64.NO_WRAP)).commit()){"Cannot persist encrypted identity"}
    }
}
