package media.togi.knockknockie.crypto

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.long
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.model.CodeDots
import media.togi.knockknockie.model.GateSigner

/** The server's published vectors (`server/testdata/vectors.json`, copied to test resources). */
class VectorsTest {
    private val vectors: JsonObject = Json.parseToJsonElement(javaClass.getResource("/vectors.json")!!.readText()).jsonObject
    private val publicKey = Base64Url.decode(vectors["publicKey"]!!.jsonPrimitive.content)!!
    private val cases: JsonArray = vectors["cases"]!!.jsonArray

    private fun case(name: String): JsonObject = cases.map { it.jsonObject }.first { it["name"]!!.jsonPrimitive.content == name }
    private fun JsonObject.text(key: String) = getValue(key).jsonPrimitive.content
    private fun JsonObject.parts() = getValue("parts").jsonObject

    @Test
    fun theKeyIdIsTheFirstSixteenHexOfTheHashOfThePublicKey() {
        assertEquals(vectors["keyId"]!!.jsonPrimitive.content, keyIdOf(publicKey))
        assertEquals(65, publicKey.size)
        assertEquals(4, publicKey[0].toInt())
    }

    @Test
    fun everyPublishedSignatureVerifiesWithTheNativeVerifier() {
        for (case in cases.map { it.jsonObject }) {
            assertTrue(case.text("name"), Verify.signature(case.text("signature"), case.text("message"), publicKey))
        }
    }

    @Test
    fun theHighSVariantsVerifyToo() {
        val highS = vectors["highS"]!!.jsonObject
        assertTrue(highS.isNotEmpty())
        for ((name, signature) in highS) {
            val case = case(name)
            assertTrue(name, Verify.signature(signature.jsonPrimitive.content, case.text("message"), publicKey))
            assertFalse(name, signature.jsonPrimitive.content == case.text("signature"))
        }
    }

    @Test
    fun aSignatureOverAnotherMessageDoesNotVerify() {
        val approve = case("approve_app")
        assertFalse(Verify.signature(approve.text("signature"), case("deny").text("message"), publicKey))
    }

    @Test
    fun apiMessagesAreBuiltLikeTheServerBuildsThem() {
        for (name in listOf("api_get", "api_post")) {
            val parts = case(name).parts()
            val message = Messages.api(
                parts.text("keyId"), parts.getValue("timestamp").jsonPrimitive.long, parts.text("nonce"),
                parts.text("method"), parts.text("path"), parts.text("body").toByteArray(),
            )
            assertEquals(name, case(name).text("message"), message)
        }
    }

    @Test
    fun theAuthHeaderCarriesTheSignedFieldsInOrder() {
        for (name in listOf("api_get", "api_post")) {
            val case = case(name)
            val fields = case.text("header").split(".")
            assertEquals(5, fields.size)
            assertEquals("v1", fields[0])
            assertEquals(case.parts().text("keyId"), fields[1])
            assertEquals(case.parts().getValue("timestamp").jsonPrimitive.long.toString(), fields[2])
            assertEquals(case.parts().text("nonce"), fields[3])
            assertEquals(case.text("signature"), fields[4])
        }
    }

    @Test
    fun pairingProofMessageMatches() {
        val parts = case("pair").parts()
        assertEquals(case("pair").text("message"), Messages.pair(parts.text("keyId"), parts.text("token")))
    }

    private fun scopeOf(text: String) = if (text == "all") ApprovalScope.All else ApprovalScope.App

    @Test
    fun decisionMessagesMatchForEveryScopeTheAppIdTheIpv6AndTheRefusal() {
        val names = cases.map { it.jsonObject }.filter { it.text("kind") == "decision" }.map { it.text("name") }
        assertEquals(setOf("approve_app", "approve_all", "approve_named_app", "deny", "approve_ipv6", "approve_bind_address", "approve_bind_network_ipv6"), names.toSet())
        for (name in names) {
            val parts = case(name).parts()
            val message = Messages.decision(
                parts.text("requestId"), parts.text("challenge"), parts.text("decision") == "approve", parts.getValue("ttlSeconds").jsonPrimitive.int,
                scopeOf(parts.text("scope")), parts.text("appId"), parts.text("host"), parts.text("ip"), parts.text("code"),
                parts["bind"]?.jsonPrimitive?.content,
            )
            assertEquals(name, case(name).text("message"), message)
        }
    }

    @Test
    fun theScopeAndTheAppIdAreInTheSignedMessageAndChangeIt() {
        val parts = case("approve_all").parts()
        fun message(scope: ApprovalScope, appId: String) = Messages.decision(
            parts.text("requestId"), parts.text("challenge"), true, 3600, scope, appId, parts.text("host"), parts.text("ip"), parts.text("code"),
        )
        assertEquals(case("approve_all").text("message"), message(ApprovalScope.All, "grafana"))
        // "everything" and "only this app" are different messages, and so are two different apps.
        assertTrue(message(ApprovalScope.All, "grafana") != message(ApprovalScope.App, "grafana"))
        assertTrue(message(ApprovalScope.App, "grafana") != message(ApprovalScope.App, "files"))
        // The signature the server published for one scope does not verify for the other.
        assertFalse(Verify.signature(case("approve_all").text("signature"), message(ApprovalScope.App, "grafana"), publicKey))
    }

    @Test
    fun aRefusalIsAlwaysScopeAppWithTtlZeroWhateverIsAsked() {
        val parts = case("deny").parts()
        val message = Messages.decision(parts.text("requestId"), parts.text("challenge"), false, 3600, ApprovalScope.All, parts.text("appId"), parts.text("host"), parts.text("ip"), parts.text("code"))
        assertEquals(case("deny").text("message"), message)
    }

    @Test
    fun endGrantMessagesMatchForAnAppAndForEverything() {
        for (name in listOf("end_grant", "end_grant_all")) {
            val parts = case(name).parts()
            assertEquals(name, case(name).text("message"), Messages.endGrant(parts.text("sessionId"), parts.text("challenge"), parts.text("appId")))
        }
        assertEquals("*", case("end_grant_all").parts().text("appId"))
    }

    @Test
    fun theSignerBuildsBodiesWhoseSignaturesVerifyAgainstThePublishedMessages() {
        val key = SoftwareKey.fromScalar(vectors["privateKey"]!!.jsonPrimitive.content, publicKey)
        val signer = GateSigner(key) { 1_765_740_000L }
        for (name in listOf("approve_app", "approve_all", "approve_named_app", "approve_ipv6")) {
            val parts = case(name).parts()
            val body = signer.decision(
                parts.text("requestId"), parts.text("challenge"), true, parts.getValue("ttlSeconds").jsonPrimitive.int,
                scopeOf(parts.text("scope")), parts.text("appId"), parts.text("host"), parts.text("ip"), parts.text("code"),
            )
            assertEquals(parts.text("scope"), body.scope)
            assertEquals("approve", body.decision)
            assertTrue(name, Verify.signature(body.signature, case(name).text("message"), publicKey))
        }
        val bound = case("approve_bind_address").parts()
        val boundBody = signer.decision(
            bound.text("requestId"), bound.text("challenge"), true, bound.getValue("ttlSeconds").jsonPrimitive.int,
            scopeOf(bound.text("scope")), bound.text("appId"), bound.text("host"), bound.text("ip"), bound.text("code"), bindAddress = true,
        )
        assertEquals("address", boundBody.bind)
        assertTrue(Verify.signature(boundBody.signature, case("approve_bind_address").text("message"), publicKey))
        val deny = case("deny").parts()
        val refusal = signer.decision(deny.text("requestId"), deny.text("challenge"), false, 3600, ApprovalScope.All, deny.text("appId"), deny.text("host"), deny.text("ip"), deny.text("code"))
        assertEquals("app", refusal.scope)
        assertEquals(0, refusal.ttlSeconds)
        assertTrue(Verify.signature(refusal.signature, case("deny").text("message"), publicKey))
        for (name in listOf("end_grant", "end_grant_all")) {
            val parts = case(name).parts()
            val ending = signer.endingGrant(parts.text("sessionId"), parts.text("challenge"), parts.text("appId"))
            assertEquals(parts.text("appId"), ending.appId)
            assertEquals(parts.text("sessionId"), ending.sessionId)
            assertTrue(name, Verify.signature(ending.signature, case(name).text("message"), publicKey))
        }
    }

    @Test
    fun endMessagesMatch() {
        val end = case("end").parts()
        assertEquals(case("end").text("message"), Messages.end(end.text("sessionId"), end.text("challenge")))
        val all = case("end_all").parts()
        assertEquals(case("end_all").text("message"), Messages.endAll(all.getValue("timestamp").jsonPrimitive.long))
    }

    @Test
    fun takingARefusalBackIsSignedOverTheRefusedChallengeAndMatchesTheVector() {
        val parts = case("undo").parts()
        assertEquals(case("undo").text("message"), Messages.undo(parts.text("requestId"), parts.text("challenge")))
        // the published signature verifies against it, and not against another challenge
        assertTrue(Verify.signature(case("undo").text("signature"), case("undo").text("message"), publicKey))
        assertFalse(Verify.signature(case("undo").text("signature"), Messages.undo(parts.text("requestId"), "another-challenge"), publicKey))
        // our own signature over the same message verifies too
        val key = SoftwareKey.fromScalar(vectors["privateKey"]!!.jsonPrimitive.content, publicKey)
        val body = GateSigner(key) { 1_765_740_000L }.undo(parts.text("requestId"), parts.text("challenge"))
        assertEquals(parts.text("requestId"), body.requestId)
        assertTrue(Verify.signature(body.signature, case("undo").text("message"), publicKey))
    }

    @Test
    fun theBodyHashOfAnEmptyBodyIsTheHashOfNothing() {
        val message = case("api_get").text("message").split("\n")
        assertEquals("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", message.last())
        assertEquals(message.last(), Messages.sha256Hex(ByteArray(0)))
    }

    @Test
    fun signingWithThePublishedTestKeyProducesSignaturesTheVerifierAccepts() {
        val key = SoftwareKey.fromScalar(vectors["privateKey"]!!.jsonPrimitive.content, publicKey)
        assertEquals(vectors["keyId"]!!.jsonPrimitive.content, key.keyId)
        for (case in cases.map { it.jsonObject }) {
            val signature = key.signature(case.text("message"))
            assertEquals(64, Base64Url.decode(signature)!!.size)
            assertTrue(case.text("name"), Verify.signature(signature, case.text("message"), publicKey))
        }
    }

    @Test
    fun theDotsAreTheOnesThePageDraws() {
        val dots = vectors["dots"]!!.jsonArray
        assertTrue(dots.isNotEmpty())
        for (entry in dots.map { it.jsonObject }) {
            val expected = entry.getValue("cells").jsonArray.map { digit -> digit.jsonArray.map { it.jsonPrimitive.int } }
            val actual = CodeDots.cells(entry.text("requestId"), entry.text("code"))
            assertEquals(entry.text("code"), expected, actual)
        }
    }

    @Test
    fun noFieldWithAControlCharacterIsEverSigned() {
        val bad = listOf("a\nb", "a\rb", "a\u0000b", "a\tb", "a\u007fb")
        for (field in bad) {
            assertThrows(field, IllegalArgumentException::class.java) { Messages.pair("010687e01558dc21", field) }
            assertThrows(field, IllegalArgumentException::class.java) { Messages.decision("r", "c", true, 60, ApprovalScope.App, "a", field, "198.51.100.7", "47") }
            assertThrows(field, IllegalArgumentException::class.java) { Messages.decision("r", "c", true, 60, ApprovalScope.App, "a", "h.example.com", field, "47") }
            assertThrows(field, IllegalArgumentException::class.java) { Messages.decision("r", "c", true, 60, ApprovalScope.App, "a", "h.example.com", "1.2.3.4", field) }
            assertThrows(field, IllegalArgumentException::class.java) { Messages.decision("r", "c", true, 60, ApprovalScope.All, field, "h.example.com", "1.2.3.4", "47") }
            assertThrows(field, IllegalArgumentException::class.java) { Messages.endGrant("s", "c", field) }
            assertThrows(field, IllegalArgumentException::class.java) { Messages.end(field, "c") }
            assertThrows(field, IllegalArgumentException::class.java) { Messages.end("s", field) }
            assertThrows(field, IllegalArgumentException::class.java) { Messages.api("k", 1, "n", "GET", field, ByteArray(0)) }
        }
    }
}
