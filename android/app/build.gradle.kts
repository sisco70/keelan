import org.jetbrains.kotlin.gradle.dsl.JvmTarget
import java.util.Properties

// Derive versionName and a monotonically increasing versionCode from ../VERSION (SemVer).
val appVersion: String = rootProject.file("../VERSION").takeIf { it.exists() }?.readText()?.trim() ?: "0.1.0"
val appVersionCode: Int = appVersion.split(".").map { it.toIntOrNull() ?: 0 }.let { parts ->
    parts.getOrElse(0) { 0 } * 10000 +
        parts.getOrElse(1) { 1 } * 100 +
        parts.getOrElse(2) { 0 }
}

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
}

android {
    namespace = "net.guarnie.keelan"
    compileSdk {
        version = release(37) {
            minorApiLevel = 2
        }
    }

    defaultConfig {
        applicationId = "net.guarnie.keelan"
        minSdk = 34
        //noinspection EditedTargetSdkVersion
        targetSdk = 37
        versionCode = appVersionCode
        versionName = appVersion
    }

    val releaseProps = Properties().apply {
        val propsFile = file("${System.getProperty("user.home")}/.config/keelan/keystore.properties")
        if (propsFile.isFile) {
            propsFile.inputStream().use { load(it) }
        }
    }
    val releaseStoreFile = System.getenv("KEELAN_STORE_FILE") ?: releaseProps.getProperty("storeFile")
    val releaseStorePassword = System.getenv("KEELAN_STORE_PASSWORD") ?: releaseProps.getProperty("storePassword")
    val releaseKeyAlias = System.getenv("KEELAN_KEY_ALIAS") ?: releaseProps.getProperty("keyAlias")
    val releaseKeyPassword = System.getenv("KEELAN_KEY_PASSWORD") ?: releaseProps.getProperty("keyPassword")

    signingConfigs {
        if (!releaseStoreFile.isNullOrBlank() &&
            !releaseStorePassword.isNullOrBlank() &&
            !releaseKeyAlias.isNullOrBlank() &&
            !releaseKeyPassword.isNullOrBlank()
        ) {
            create("release") {
                storeFile = file(releaseStoreFile)
                storePassword = releaseStorePassword
                keyAlias = releaseKeyAlias
                keyPassword = releaseKeyPassword
            }
        }
    }

    buildTypes {
        release {
            signingConfig = signingConfigs.findByName("release")
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro"
            )
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        compose = true
    }

    packaging {
        jniLibs {
            keepDebugSymbols += "**/libandroidx.graphics.path.so"
        }
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(JvmTarget.JVM_17)
    }
}

dependencies {
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.lifecycle.runtime.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(platform(libs.androidx.compose.bom))
    implementation(libs.androidx.ui)
    implementation(libs.androidx.ui.graphics)
    implementation(libs.androidx.material3)
    implementation(libs.androidx.work.runtime.ktx)
    implementation(libs.okhttp)
    implementation(libs.kotlinx.coroutines.android)
}
