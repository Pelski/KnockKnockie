# kotlinx.serialization: the wire models are looked up through their generated serializers, which the library's own
# consumer rules keep. What is added here is what the app itself reaches by name.

# WorkManager instantiates the worker by its class name from the persisted work request.
-keep class media.togi.knockknockie.push.DecisionWorker { <init>(...); }

# Entry points the manifest names.
-keep class media.togi.knockknockie.push.DecisionReceiver
-keep class media.togi.knockknockie.push.KnockieMessagingService

# Keep line numbers for readable stack traces, hide the source file name.
-keepattributes SourceFile,LineNumberTable
-renamesourcefileattribute SourceFile
