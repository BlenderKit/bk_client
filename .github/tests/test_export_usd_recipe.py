"""Tests for the bundled Blender USD export recipe (client/tools/export_usd.py), with a fake ``bpy``."""

from __future__ import annotations

import importlib.util
import json
import sys
import tempfile
import unittest
from pathlib import Path
from types import ModuleType, SimpleNamespace
from unittest import mock

RECIPE = Path(__file__).resolve().parents[2] / "client" / "tools" / "export_usd.py"


def _load_recipe() -> ModuleType:
    spec = importlib.util.spec_from_file_location("bk_test_export_usd", RECIPE)
    if spec is None or spec.loader is None:
        raise ImportError(RECIPE)
    module = importlib.util.module_from_spec(spec)
    with mock.patch.dict(sys.modules, {"bpy": ModuleType("bpy")}):
        spec.loader.exec_module(module)
    return module


class _Polygons(list):
    def foreach_get(self, attr: str, out: list) -> None:
        out[:] = [getattr(p, attr) for p in self]

    def foreach_set(self, attr: str, values: list) -> None:
        for poly, value in zip(self, values, strict=True):
            setattr(poly, attr, value)


class _Materials(list):
    def clear(self) -> None:
        del self[:]


def _mesh_object(name: str, slot_names: list[str], face_slots: list[int]) -> SimpleNamespace:
    mats = [SimpleNamespace(name=n) for n in slot_names]
    data = SimpleNamespace(
        polygons=_Polygons(SimpleNamespace(material_index=i) for i in face_slots),
        materials=_Materials(mats),
        update=lambda: None,
    )
    return SimpleNamespace(
        name=name, type="MESH", data=data, material_slots=[SimpleNamespace(material=m) for m in mats]
    )


class ForceSingleMaterialTest(unittest.TestCase):
    """Material slots left after the split pass."""

    def setUp(self) -> None:
        """Load the recipe with logging silenced."""
        self.recipe = _load_recipe()
        self.recipe.log = lambda _msg: None

    def _run(self, *objects: SimpleNamespace) -> None:
        scene = SimpleNamespace(objects=list(objects))
        with mock.patch.object(self.recipe, "bpy", SimpleNamespace(context=SimpleNamespace(scene=scene))):
            self.recipe._force_single_material_per_mesh()  # noqa: SLF001

    def test_multi_material_mesh_keeps_every_used_material(self) -> None:
        """A rigged mesh keeps each used material, so USD gets one GeomSubset per material."""
        # A rigged character: three materials in use, one unused slot.
        obj = _mesh_object("Body", ["Camo", "Unused", "Boot", "Face"], [0, 2, 3, 0, 2])
        self._run(obj)
        self.assertEqual([m.name for m in obj.data.materials], ["Camo", "Boot", "Face"])
        self.assertEqual([p.material_index for p in obj.data.polygons], [0, 1, 2, 0, 1])

    def test_single_used_material_collapses_to_one_slot(self) -> None:
        """Unused slots are dropped."""
        obj = _mesh_object("Prop", ["Unused", "Wood"], [1, 1, 1])
        self._run(obj)
        self.assertEqual([m.name for m in obj.data.materials], ["Wood"])
        self.assertEqual([p.material_index for p in obj.data.polygons], [0, 0, 0])

    def test_duplicate_slots_of_one_material_merge(self) -> None:
        """Two slots holding the same material become one."""
        obj = _mesh_object("Prop", ["Wood", "Metal"], [0, 1, 0])
        obj.material_slots.append(SimpleNamespace(material=obj.material_slots[0].material))
        obj.data.polygons.append(SimpleNamespace(material_index=2))
        self._run(obj)
        self.assertEqual([m.name for m in obj.data.materials], ["Wood", "Metal"])
        self.assertEqual([p.material_index for p in obj.data.polygons], [0, 1, 0, 0])


class ExportStampTest(unittest.TestCase):
    """The ``<stem>.export.json`` stamp callers use to drop stale cached exports."""

    def setUp(self) -> None:
        """Load the recipe with a fake source .blend in a temp folder."""
        self.recipe = _load_recipe()
        self.tmp = Path(tempfile.mkdtemp())
        self.blend = self.tmp / "asset.blend"
        self.blend.write_bytes(b"BLENDER")
        self.out = self.tmp / "asset.usd"
        self.stamp = self.tmp / "asset.export.json"
        self.recipe.bpy = SimpleNamespace(data=SimpleNamespace(filepath=""))
        self.recipe._parse_args = lambda: {"blend_path": str(self.blend), "out_usd": str(self.out)}  # noqa: SLF001

    def test_successful_export_writes_stamp(self) -> None:
        """A finished export replaces any old stamp with the current version."""
        self.stamp.write_text('{"export_format_version": 1}', encoding="utf-8")

        def _export(*_args, **_kwargs) -> str:
            self.assertFalse(self.stamp.exists(), "an old stamp must not survive into a new export")
            self.out.write_bytes(b"usd")
            return str(self.out)

        self.recipe.export_to_usd = _export
        self.assertEqual(self.recipe.main(), 0)
        self.assertEqual(
            json.loads(self.stamp.read_text(encoding="utf-8")),
            {"export_format_version": self.recipe.EXPORT_FORMAT_VERSION},
        )

    def test_failed_export_leaves_no_stamp(self) -> None:
        """A failed export must not look current."""
        self.stamp.write_text('{"export_format_version": 2}', encoding="utf-8")

        def _export(*_args, **_kwargs) -> str:
            raise RuntimeError("boom")

        self.recipe.export_to_usd = _export
        with mock.patch("sys.stdout"):
            self.assertEqual(self.recipe.main(), 1)
        self.assertFalse(self.stamp.exists())
        self.assertGreaterEqual(self.recipe.EXPORT_FORMAT_VERSION, 2)


if __name__ == "__main__":
    unittest.main()
