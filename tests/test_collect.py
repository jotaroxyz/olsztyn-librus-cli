import unittest

from frekwencja.collect import Row, collect, percent


class PercentTests(unittest.TestCase):
    def test_defaults_and_options(self):
        row = Row("X", present=40, late=10, excused=10, absent=40, exempt=100)
        self.assertEqual(percent(row), "50,0%")
        self.assertEqual(percent(row, late_as_present=False), "40,0%")
        self.assertEqual(percent(row, exempt_as_absent=True), "25,0%")

    def test_half_up_rounding(self):
        self.assertEqual(percent(Row("X", present=1, absent=15)), "6,3%")

    def test_empty(self):
        self.assertEqual(percent(Row("X")), "—")


class FakeHttp:
    def __init__(self, attendances, html="", timetables=None):
        self.attendances = attendances
        self.html = html
        self.timetables = timetables or {}
        self.timetable_calls = []

    def get_json(self, path):
        if path.startswith("/gateway/api/2.0/Attendances"):
            return {"Attendances": self.attendances}
        if path.startswith("/gateway/api/2.0/Timetables"):
            week = path.split("weekStart=", 1)[1]
            self.timetable_calls.append(week)
            return {"Timetable": self.timetables.get(week, {})}
        raise AssertionError(path)

    def get(self, path):
        if path == "/przegladaj_nb/uczen":
            return self.html
        raise AssertionError(path)


HTML = """
<a class="ocena" title="&lt;b&gt;Lekcja:&lt;/b&gt; Biologia &lt;br&gt; Temat zajęć: Komórki"
   onclick="przegladaj_nb/szczegoly/1">x</a>
<a class="ocena" title="Lekcja: Matematyka Temat zajęć: Ułamki"
   onclick="przegladaj_nb/szczegoly/2">x</a>
"""


class CollectTests(unittest.TestCase):
    def test_mapping_dedup_and_conflicts(self):
        attendances = [
            {"Id": 1, "Date": "2024-03-04", "LessonNo": 1,
             "Type": {"Id": 100}, "Lesson": {"Id": 10}},
            {"Id": 2, "Date": "2024-03-05", "LessonNo": 2,
             "Type": {"Id": 2}, "Lesson": {"Id": 20}},
            {"Id": 3, "Date": "2024-03-06", "LessonNo": 3,
             "Type": {"Id": 100}, "Lesson": {"Id": 30}},
            {"Id": 4, "Date": "2024-03-04", "LessonNo": 1,
             "Type": {"Id": 100}, "Lesson": {"Id": 10}},
            {"Id": 5, "Date": "2024-03-05", "LessonNo": 2,
             "Type": {"Id": 1}, "Lesson": {"Id": 20}},
        ]
        timetables = {
            "2024-03-04": {
                "Monday": [[{"Lesson": {"Id": 30}, "Subject": {"Name": "Fizyka"}}]]
            }
        }
        http = FakeHttp(attendances, HTML, timetables)
        report = collect(http)

        by_name = {row.name: row for row in report.rows}
        self.assertEqual(by_name["Biologia"].present, 1)
        self.assertEqual(by_name["Fizyka"].present, 1)
        self.assertEqual(by_name["Matematyka"].unknown, 1)
        self.assertEqual(report.total.present, 2)
        self.assertEqual(report.total.unknown, 1)
        self.assertEqual(report.raw_count, 5)
        self.assertEqual(http.timetable_calls, ["2024-03-04"])
        self.assertIn("Pominięte powtórzenia: 2.", report.warnings)
        self.assertIn(
            "Sprzeczne wpisy: 1. Wyłączono z procentu.", report.warnings
        )
        self.assertIn(
            "Nieznane lub sprzeczne typy wyłączono z procentu.", report.warnings
        )

    def test_unknown_lesson_id(self):
        attendances = [
            {"Id": 1, "Date": "2024-03-04", "LessonNo": 1,
             "Type": {"Id": 4}, "Lesson": {"Id": 99}},
        ]
        report = collect(FakeHttp(attendances))
        self.assertEqual(len(report.rows), 1)
        self.assertEqual(report.rows[0].name, "Nieznany przedmiot (99)")
        self.assertEqual(report.rows[0].exempt, 1)
        self.assertEqual(report.total.exempt, 1)
        self.assertIn(
            "Nie wszystkie ID udało się przypisać do nazw. "
            "Są uwzględnione w sumie.",
            report.warnings,
        )

    def test_missing_attendances_list(self):
        class BadHttp:
            def get_json(self, path):
                return {}

            def get(self, path):
                raise AssertionError(path)

        with self.assertRaisesRegex(
            RuntimeError, "Brak listy Attendances"
        ):
            collect(BadHttp())


if __name__ == "__main__":
    unittest.main()
