import groovy.json.JsonSlurper
import java.util.Properties

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    // The Flutter Gradle Plugin must be applied after the Android and Kotlin Gradle plugins.
    id("dev.flutter.flutter-gradle-plugin")
}


// Release signing comes from CI Secrets or a private, ignored key.properties.
val releaseKeys = Properties()
val releaseKeyFile = rootProject.file("key.properties")
if (releaseKeyFile.exists()) releaseKeyFile.inputStream().use { releaseKeys.load(it) }
fun signingValue(environment: String, property: String): String? =
    System.getenv(environment)?.takeIf { it.isNotBlank() }
        ?: releaseKeys.getProperty(property)?.takeIf { it.isNotBlank() }
val releaseStore = signingValue("CROC_ANDROID_KEYSTORE", "storeFile")
val releaseStorePassword = signingValue("CROC_ANDROID_STORE_PASSWORD", "storePassword")
val releaseAlias = signingValue("CROC_ANDROID_KEY_ALIAS", "keyAlias")
val releaseKeyPassword = signingValue("CROC_ANDROID_KEY_PASSWORD", "keyPassword")
val hasReleaseSigning = listOf(releaseStore, releaseStorePassword, releaseAlias, releaseKeyPassword).all { it != null }
val allowDebugSigning = System.getenv("CROC_ALLOW_DEBUG_SIGNING") == "1"
if (gradle.startParameter.taskNames.any { it.contains("release", ignoreCase = true) } &&
    !hasReleaseSigning && !allowDebugSigning) {
    throw GradleException("Release signing is required. Configure CROC_ANDROID_* signing variables or android/key.properties. For local testing only, explicitly set CROC_ALLOW_DEBUG_SIGNING=1.")
}

android {
    namespace = "com.tuanngthuet.croc_nearby_app"
    compileSdk = flutter.compileSdkVersion
    ndkVersion = "28.2.13676358"

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    defaultConfig {
        applicationId = "com.tuanngthuet.croc_nearby_app"
        val fcmFile=file("../../../bridge/firebase-config.json")
        if(fcmFile.exists()) {
            val cfg=JsonSlurper().parse(fcmFile) as Map<*, *>
            if((cfg["android_app_id"] as? String).orEmpty().isNotEmpty()) {
                resValue("string","google_app_id",cfg["android_app_id"] as String)
                resValue("string","google_api_key",cfg["api_key"] as String)
                resValue("string","project_id",cfg["project_id"] as String)
                resValue("string","gcm_defaultSenderId",cfg["sender_id"] as String)
            }
        }
        // Hardware fixtures must never replace or uninstall the user's app.
        if (System.getenv("CROC_ANDROID_FIXTURE") == "1") {
            applicationIdSuffix = ".fixture"
        }
        // You can update the following values to match your application needs.
        // For more information, see: https://flutter.dev/to/review-gradle-config.
        minSdk = 29
        targetSdk = flutter.targetSdkVersion
        versionCode = flutter.versionCode
        versionName = flutter.versionName
        ndk { abiFilters += listOf(System.getenv("CROC_ANDROID_ABI") ?: "arm64-v8a") }
        externalNativeBuild { cmake { cppFlags += "-std=c++17"; abiFilters += listOf(System.getenv("CROC_ANDROID_ABI") ?: "arm64-v8a") } }
    }

    signingConfigs {
        create("release") {
            if (hasReleaseSigning) {
                storeFile = file(releaseStore!!)
                storePassword = releaseStorePassword
                keyAlias = releaseAlias
                keyPassword = releaseKeyPassword
            }
        }
    }
    buildTypes {
        release {
            isDebuggable = false
            signingConfig = if (hasReleaseSigning) signingConfigs.getByName("release")
                else if (allowDebugSigning) signingConfigs.getByName("debug") else null
        }
    }
    externalNativeBuild { cmake { path = file("src/main/cpp/CMakeLists.txt"); version = "3.22.1" } }
}

kotlin {
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}

flutter {
    source = "../.."
}

dependencies {
    implementation("androidx.documentfile:documentfile:1.1.0")
    testImplementation("junit:junit:4.13.2")
}
