# Repository-level checks. The server has its own Makefile (server/Makefile: build, test, e2e, image).
# `make help` lists the targets here.

.PHONY: help test vectors-check e2e-proxies ios-test android-test image

help:
	@echo "test            server tests with the race detector, and vectors-check"
	@echo "vectors-check   the three copies of the signature test vectors are identical"
	@echo "e2e-proxies     the end-to-end walk behind real Caddy, Traefik and nginx (they must be installed)"
	@echo "ios-test        swift test of the iOS package (macOS with Xcode)"
	@echo "android-test    gradle unit tests and debug build of the Android app (JDK and Android SDK)"
	@echo "image           build the container image as 'knockknockie'"

test: vectors-check
	$(MAKE) -C server race

# server/testdata/vectors.json is the source; both apps test against a copy.
vectors-check:
	cmp server/testdata/vectors.json ios/Packages/KnockieKit/Tests/KnockieCoreTests/Resources/vectors.json
	cmp server/testdata/vectors.json android/app/src/test/resources/vectors.json

e2e-proxies:
	$(MAKE) -C server e2e-proxies

ios-test:
	cd ios/Packages/KnockieKit && swift test

android-test:
	cd android && ./gradlew test assembleDebug lintDebug

image:
	$(MAKE) -C server image
