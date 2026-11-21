import groovy.json.JsonSlurper

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    // The Flutter Gradle Plugin must be applied after the Android and Kotlin Gradle plugins.
    id("dev.flutter.flutter-gradle-plugin")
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

    buildTypes {
        release {
            // TODO: Add your own signing config for the release build.
            // Signing with the debug keys for now, so `flutter run --release` works.
            signingConfig = signingConfigs.getByName("debug")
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
