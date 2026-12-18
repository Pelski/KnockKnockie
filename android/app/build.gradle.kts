import java.util.Properties

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
}

// Push is a build-time switch: with app/google-services.json the app is built with Firebase Cloud Messaging, without
// it nothing from Firebase is compiled in and the app simply has no push. The file is supplied by whoever builds the
// app and is never committed.
val googleServices = layout.projectDirectory.file("google-services.json").asFile
val pushEnabled = googleServices.exists()
if (pushEnabled) apply(plugin = libs.plugins.google.services.get().pluginId)

// Release signing comes from keystore.properties (git-ignored) or from environment variables; with neither, the
// release APK is built unsigned.
val signing = Properties().apply {
    val file = rootProject.file("keystore.properties")
    if (file.exists()) file.inputStream().use { load(it) }
}

fun signingValue(key: String, env: String): String? = signing.getProperty(key) ?: System.getenv(env)

android {
    namespace = "media.togi.knockknockie"
    // The current AndroidX libraries want to be compiled against API 37.1; targetSdk stays at 36 until the behaviour
    // changes of the newer release have been looked at.
    compileSdk {
        version = release(37) { minorApiLevel = 1 }
    }

    defaultConfig {
        applicationId = providers.gradleProperty("knockie.applicationId").get()
        minSdk = 28
        targetSdk = 36
        versionCode = providers.gradleProperty("knockie.versionCode").orElse("1").get().toInt()
        versionName = providers.gradleProperty("knockie.versionName").orElse("2026.12.0").get()
        manifestPlaceholders["pushServiceEnabled"] = pushEnabled.toString()
    }

    val storeFile = signingValue("storeFile", "KNOCKIE_KEYSTORE")
    if (storeFile != null) {
        signingConfigs.create("release") {
            this.storeFile = rootProject.file(storeFile)
            storePassword = signingValue("storePassword", "KNOCKIE_KEYSTORE_PASSWORD")
            keyAlias = signingValue("keyAlias", "KNOCKIE_KEY_ALIAS")
            keyPassword = signingValue("keyPassword", "KNOCKIE_KEY_PASSWORD")
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            signingConfigs.findByName("release")?.let { signingConfig = it }
        }
    }

    sourceSets {
        getByName("main") {
            kotlin.directories.add(if (pushEnabled) "src/push/kotlin" else "src/nopush/kotlin")
        }
    }

    // Per-app language (Android 13+): the app lists the languages it has strings for.
    androidResources {
        generateLocaleConfig = true
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    lint {
        // The push service class only exists when Firebase is compiled in; its manifest entry is disabled otherwise.
        disable += "MissingClass"
        // The square and round PNG launcher icons are the density-based fallbacks beside the adaptive icon.
        disable += "IconXmlAndPng"
        warningsAsErrors = false
        abortOnError = true
    }

    testOptions {
        unitTests.all { it.useJUnit() }
    }

    packaging {
        resources.excludes += "/META-INF/{AL2.0,LGPL2.1}"
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
        allWarningsAsErrors.set(false)
    }
}

dependencies {
    implementation(platform(libs.compose.bom))
    implementation(libs.compose.ui)
    implementation(libs.compose.material3)
    implementation(libs.compose.material.icons.core)
    implementation(libs.compose.ui.tooling.preview)
    debugImplementation(libs.compose.ui.tooling)

    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(libs.androidx.biometric)
    implementation(libs.androidx.work.runtime)
    implementation(libs.androidx.camera.core)
    implementation(libs.androidx.camera.camera2)
    implementation(libs.androidx.camera.lifecycle)
    implementation(libs.androidx.camera.view)
    implementation(libs.kotlinx.coroutines.android)
    implementation(libs.kotlinx.serialization.json)
    implementation(libs.zxing.core)

    if (pushEnabled) {
        implementation(platform(libs.firebase.bom))
        implementation(libs.firebase.messaging)
    }

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
}
