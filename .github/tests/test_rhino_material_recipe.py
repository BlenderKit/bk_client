"""Tests for the bundled Rhino material recipe (client/tools/rhino_material.py), with a fake ``bpy``."""

from __future__ import annotations

import contextlib
import importlib.util
import io
import os
import sys
import unittest
from pathlib import Path
from types import ModuleType, SimpleNamespace
from unittest import mock

RECIPE = Path(__file__).resolve().parents[2] / "client" / "tools" / "rhino_material.py"
TEX_DIR = "//textures/"


def _fake_bpy() -> ModuleType:
    bpy = ModuleType("bpy")
    bpy.path = SimpleNamespace(basename=lambda p: os.path.basename(p[2:] if p.startswith("//") else p))
    bpy.data = SimpleNamespace(images=[])
    return bpy


def _load_recipe() -> ModuleType:
    """Run the recipe up to its main block, which stops without the ``--`` params argument."""
    spec = importlib.util.spec_from_file_location("bk_test_rhino_material", RECIPE)
    if spec is None or spec.loader is None:
        raise ImportError(RECIPE)
    module = importlib.util.module_from_spec(spec)
    with (
        mock.patch.dict(sys.modules, {"bpy": _fake_bpy()}),
        mock.patch.object(sys, "argv", ["blender"]),
        contextlib.redirect_stderr(io.StringIO()),
        contextlib.suppress(SystemExit),
    ):
        spec.loader.exec_module(module)
    return module


class GetTextureFilepathTest(unittest.TestCase):
    """Unpacked textures always land inside the textures folder."""

    def setUp(self) -> None:
        """Load the recipe."""
        self.recipe = _load_recipe()

    def _path(self, name: str, filepath: str = "") -> str:
        image = SimpleNamespace(name=name, filepath=filepath, packed_files=[])
        return self.recipe.get_texture_filepath(TEX_DIR, image)

    def test_normal_image_name(self) -> None:
        """A plain image name keeps its stem."""
        self.assertEqual(self._path("wood.png"), os.path.join(TEX_DIR, "wood"))

    def test_normal_file_path(self) -> None:
        """A packed file path keeps its file name."""
        self.assertEqual(self._path("wood.png", "//old/wood_diffuse.png"), os.path.join(TEX_DIR, "wood_diffuse.png"))

    def test_absolute_posix_image_name(self) -> None:
        """A full path as image name keeps only its last part."""
        self.assertEqual(self._path("/opt/x"), os.path.join(TEX_DIR, "x"))

    def test_windows_drive_image_name(self) -> None:
        """A drive letter and folders are dropped."""
        self.assertEqual(self._path("C:\\x\\y"), os.path.join(TEX_DIR, "y"))

    def test_network_share_image_name(self) -> None:
        """A network share path keeps only its last part."""
        self.assertEqual(self._path("\\\\h\\s\\x"), os.path.join(TEX_DIR, "x"))

    def test_dot_dot_image_name(self) -> None:
        """An image name without a usable stem gets a default name."""
        self.assertEqual(self._path(".."), os.path.join(TEX_DIR, "texture"))

    def test_dot_dot_file_path(self) -> None:
        """A packed file path ending in the parent folder gets a default name."""
        self.assertEqual(self._path("wood.png", "//textures/.."), os.path.join(TEX_DIR, "texture"))


if __name__ == "__main__":
    unittest.main()
