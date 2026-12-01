import unittest

from frekwencja.session import ATTENDANCES_PATH, BASE_URL, Http, _session_ok


class FakeRequest:
    def __init__(self, response=None, error=None):
        self.response = response
        self.error = error
        self.calls = []

    def get(self, url, timeout=30000):
        self.calls.append((url, timeout))
        if self.error is not None:
            raise self.error
        return self.response


class FakeContext:
    def __init__(self, response=None, error=None):
        self.request = FakeRequest(response, error)


class FakeResponse:
    def __init__(self, status=200, text="", json_data=None, json_error=False):
        self.status = status
        self._text = text
        self._json = json_data
        self._json_error = json_error

    def json(self):
        if self._json_error:
            raise ValueError("not json")
        return self._json

    def text(self):
        return self._text


class SessionOkTests(unittest.TestCase):
    def check(self, response, expected):
        self.assertIs(_session_ok(FakeContext(response)), expected)

    def test_unauthorized(self):
        self.check(FakeResponse(401), False)

    def test_forbidden(self):
        self.check(FakeResponse(403), False)

    def test_empty_attendances(self):
        self.check(FakeResponse(json_data={"Attendances": []}), True)

    def test_null_attendances(self):
        self.check(FakeResponse(json_data={"Attendances": None}), False)

    def test_non_json(self):
        self.check(FakeResponse(json_error=True), False)

    def test_server_error(self):
        with self.assertRaisesRegex(RuntimeError, "HTTP 500"):
            _session_ok(FakeContext(FakeResponse(500)))

    def test_connection_error(self):
        with self.assertRaisesRegex(RuntimeError, "Nie można połączyć"):
            _session_ok(FakeContext(error=OSError("boom")))


class HttpTests(unittest.TestCase):
    def test_get_returns_text(self):
        request = FakeRequest(FakeResponse(text="ok"))
        self.assertEqual(Http(request).get("/x"), "ok")
        self.assertTrue(request.calls[0][0].startswith(BASE_URL))

    def test_relative_path_rejected(self):
        with self.assertRaises(ValueError):
            Http(FakeRequest()).get("x")

    def test_non_200_raises(self):
        with self.assertRaisesRegex(RuntimeError, "HTTP 500"):
            Http(FakeRequest(FakeResponse(500))).get("/x")

    def test_url_starts_with_base_url(self):
        request = FakeRequest(FakeResponse(text="ok"))
        Http(request).get(ATTENDANCES_PATH)
        url = request.calls[0][0]
        self.assertTrue(url.startswith(BASE_URL))
        self.assertTrue(url.endswith(ATTENDANCES_PATH))


if __name__ == "__main__":
    unittest.main()
