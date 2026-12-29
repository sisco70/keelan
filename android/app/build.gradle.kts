import org.jetbrains.kotlin.gradle.dsl.JvmTarget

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
    namespace = "net.guarnie.keesync"
    compileSdk {
        version = release(37) {
            minorApiLevel = 2
        }
    }

    defaultConfig {
        applicationId = "net.guarnie.keesync"
        minSdk = 34
        //noinspection EditedTargetSdkVersion
        targetSdk = 37
        versionCode = appVersionCode
        versionName = appVersion
    }

    buildTypes {
        release {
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
