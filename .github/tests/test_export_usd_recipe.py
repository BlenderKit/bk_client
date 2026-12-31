"""Tests for the bundled Blender USD export recipe (client/tools/export_usd.py), with a fake ``bpy``."""

from __future__ import annotations

import importlib.util
import json
import sys
import tempfile
import unittest
import xml.etree.ElementTree as ET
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


class _Inputs(list):
    def __getitem__(self, key):
        return next(s for s in self if s.name == key) if isinstance(key, str) else super().__getitem__(key)


def _node(kind: str, name: str, inputs: dict | None = None, **attrs: object) -> SimpleNamespace:
    """Build a fake node; an input given as a node is linked to that node's output."""
    node = SimpleNamespace(type=kind, name=name, inputs=_Inputs(), **attrs)
    node.out = SimpleNamespace(node=node)
    for label, value in (inputs or {}).items():
        linked = isinstance(value, SimpleNamespace)
        socket = SimpleNamespace(name=label, enabled=True, default_value=None if linked else value)
        socket.type = "VALUE" if label in ("Factor", "Strength", "Height", "Roughness") else "RGBA"
        if linked and value.type.startswith(("BSDF_", "MIX_SHADER", "ADD_SHADER")):
            socket.type = "SHADER"
        socket.is_linked = linked
        socket.links = [SimpleNamespace(from_socket=value.out, to_socket=socket)] if linked else []
        node.inputs.append(socket)
    return node


class _Links:
    def remove(self, link: SimpleNamespace) -> None:
        link.to_socket.links.remove(link)
        link.to_socket.is_linked = False

    def new(self, source: SimpleNamespace, socket: SimpleNamespace) -> None:
        socket.links.append(SimpleNamespace(from_socket=source, to_socket=socket))
        socket.is_linked = True


_PRINCIPLED_INPUTS = {
    "Base Color": (1, 0, 0, 1),
    "Roughness": 0.1,
    "IOR": 1.4,
    "Normal": None,
    "Transmission Weight": 1.0,
}


class PreviewTextureTest(unittest.TestCase):
    """The image each UsdPreviewSurface input gets from a Blender node graph."""

    def setUp(self) -> None:
        """Load the recipe and make two images."""
        self.recipe = _load_recipe()
        self.recipe.log = lambda _msg: None
        self.albedo = _node("TEX_IMAGE", "albedo")
        self.mask = _node("TEX_IMAGE", "mask")

    def _simplify(self, **inputs: object) -> tuple[int, dict]:
        """Simplify a material; return the change count and each input's source node name."""
        shader = _node("BSDF_PRINCIPLED", "shader", {k.replace("_", " "): v for k, v in inputs.items()})
        material = SimpleNamespace(name="m", node_tree=SimpleNamespace(nodes=[shader], links=_Links()))
        self.recipe.bpy = SimpleNamespace(data=SimpleNamespace(materials=[material]))
        changed = self.recipe._simplify_materials_for_preview()  # noqa: SLF001
        return changed, {s.name: s.links[0].from_socket.node.name if s.links else None for s in shader.inputs}

    def _mix(self, factor: object, a: object, b: object) -> SimpleNamespace:
        return _node("MIX", "mix", {"Factor": factor, "A": a, "B": b}, blend_type="MIX", data_type="RGBA")

    def test_mix_mask_is_not_the_colour(self) -> None:
        """An image mixed by a mask is exported, not the mask."""
        self.assertEqual(
            self._simplify(Base_Color=self._mix(self.mask, self.albedo, (1, 0, 0))), (1, {"Base Color": "albedo"})
        )

    def test_mix_of_plain_colours_drops_the_mask(self) -> None:
        """Without an image among the mixed colours there is no texture to export."""
        self.assertEqual(
            self._simplify(Base_Color=self._mix(self.mask, (0, 0, 0), (1, 1, 1))), (1, {"Base Color": None})
        )

    def test_constant_factor_picks_the_stronger_side(self) -> None:
        """A fixed factor decides between two images."""
        other = _node("TEX_IMAGE", "other")
        for factor, expected in ((0.0, "albedo"), (0.3, "albedo"), (0.7, "other"), (1.0, "other")):
            with self.subTest(factor=factor):
                _, sources = self._simplify(Base_Color=self._mix(factor, self.albedo, other))
                self.assertIn(sources["Base Color"], (expected, "mix"))
                if expected == "other":
                    self.assertEqual(sources["Base Color"], "other")

    def test_bump_height_is_not_a_normal_map(self) -> None:
        """A bump height leaves the normal input empty."""
        bump = _node("BUMP", "bump", {"Strength": 0.1, "Height": self.albedo, "Normal": (0, 0, 0)})
        self.assertEqual(self._simplify(Normal=bump), (1, {"Normal": None}))

    def test_bump_on_top_of_a_normal_map_keeps_the_normal_map(self) -> None:
        """The normal map below a bump is used."""
        normal_map = _node("NORMAL_MAP", "normal_map", {"Strength": 1.0, "Color": self.mask})
        bump = _node("BUMP", "bump", {"Height": self.albedo, "Normal": normal_map})
        self.assertEqual(self._simplify(Normal=bump), (1, {"Normal": "normal_map"}))

    def test_correct_graphs_are_left_alone(self) -> None:
        """Inputs that already lead to the right image keep their nodes."""
        invert = _node("INVERT", "invert", {"Factor": 1.0, "Color": self.mask})
        normal_map = _node("NORMAL_MAP", "normal_map", {"Strength": 1.0, "Color": self.mask})
        self.assertEqual(
            self._simplify(Base_Color=self.albedo, Roughness=invert, Normal=normal_map),
            (0, {"Base Color": "albedo", "Roughness": "invert", "Normal": "normal_map"}),
        )


class SplitSharedMeshTest(unittest.TestCase):
    """Objects sharing one multi-material mesh."""

    def test_shared_mesh_is_copied_before_the_split(self) -> None:
        """Separating one object must not take parts away from the others."""
        recipe = _load_recipe()
        recipe.log = lambda _msg: None
        first, second = (_mesh_object(name, ["Rubber", "Chrome"], [0, 1]) for name in ("Wheel", "Wheel.001"))
        shared = second.data = first.data
        for obj in (first, second):
            obj.modifiers, obj.parent, obj.parent_type = [], None, "OBJECT"
        shared.users = 2

        def copy() -> SimpleNamespace:
            shared.users -= 1
            return SimpleNamespace(users=1, polygons=_Polygons(shared.polygons), materials=_Materials(shared.materials))

        shared.copy = copy
        context = mock.MagicMock()
        context.scene.objects = [first, second]
        with mock.patch.object(recipe, "bpy", SimpleNamespace(context=context, ops=mock.MagicMock())):
            recipe._split_meshes_by_material()  # noqa: SLF001
        self.assertIsNot(first.data, shared)
        self.assertIs(second.data, shared)


class SurfaceConversionTest(unittest.TestCase):
    """Materials changed before the export because USD and MaterialX cannot express them."""

    def setUp(self) -> None:
        """Load the recipe with logging silenced."""
        self.recipe = _load_recipe()
        self.recipe.log = lambda _msg: None

    def _material(self, surface: SimpleNamespace, **attrs: object) -> SimpleNamespace:
        """Return a material whose output shows *surface*."""
        output = _node("OUTPUT_MATERIAL", "output", {"Surface": surface, "Displacement": _node("DISPLACEMENT", "d")})
        output.is_active_output = True
        for socket in output.inputs:
            for link in socket.links:
                link.from_node = link.from_socket.node
        nodes = mock.MagicMock()
        nodes.__iter__.side_effect = lambda: iter([output])
        material = SimpleNamespace(name="m", node_tree=SimpleNamespace(nodes=nodes, links=_Links()), **attrs)
        self.recipe.bpy = SimpleNamespace(data=SimpleNamespace(materials=[material]))
        return material

    def _glass_mix(self, other: str) -> SimpleNamespace:
        glass = _node("BSDF_GLASS", "glass", {"Color": (1, 0, 0, 1), "Roughness": 0.1, "IOR": 1.4, "Normal": (0, 0, 0)})
        mix = _node("MIX_SHADER", "mix", {"Fac": 0.5, "A": _node(other, "other"), "B": glass})
        for socket in mix.inputs:
            for link in socket.links:
                link.from_node = link.from_socket.node
        return mix

    def test_glass_becomes_a_transmissive_principled(self) -> None:
        """Glass mixed with Transparent keeps its colour, roughness and IOR."""
        material = self._material(self._glass_mix("BSDF_TRANSPARENT"))
        sockets = {name: SimpleNamespace(default_value=None) for name in _PRINCIPLED_INPUTS}
        material.node_tree.nodes.new.return_value = SimpleNamespace(
            inputs=sockets, outputs={"BSDF": SimpleNamespace(node=None)}
        )
        self.assertEqual(self.recipe._convert_glass_shaders(), 1)  # noqa: SLF001
        self.assertEqual({name: socket.default_value for name, socket in sockets.items()}, _PRINCIPLED_INPUTS)

    def test_transparent_with_glossy_is_glass(self) -> None:
        """Glass built from Transparent and Glossy, blended by a view angle node, is see-through."""
        clear = _node("BSDF_TRANSPARENT", "clear", {"Color": (1, 1, 1, 1)})
        glossy = _node("BSDF_GLOSSY", "glossy", {"Color": (0.8, 0.8, 0.8, 1), "Roughness": 0.1, "Normal": (0, 0, 0)})
        mix = _node("MIX_SHADER", "mix", {"Factor": _node("LAYER_WEIGHT", "angle"), "A": clear, "B": glossy})
        for socket in mix.inputs:
            for link in socket.links:
                link.from_node = link.from_socket.node
        shaders = self.recipe._surface_shaders(SimpleNamespace(links=[SimpleNamespace(from_node=mix)]))  # noqa: SLF001
        self.assertEqual(shaders, [clear, glossy])
        sources = self.recipe._glass_sources(shaders)  # noqa: SLF001
        self.assertIs(sources["Base Color"], clear.inputs["Color"])
        self.assertIs(sources["Roughness"], glossy.inputs["Roughness"])
        for others in ([clear], [glossy], [clear, glossy, _node("BSDF_DIFFUSE", "paint")]):
            self.assertEqual(self.recipe._glass_sources(others), {})  # noqa: SLF001

    def test_flattened_color_nodes_keep_their_value(self) -> None:
        """RGB and Value nodes hold their value on the output, which has to survive the flattening of node groups."""

        def node(kind: str, value: object) -> SimpleNamespace:
            return SimpleNamespace(
                type=kind,
                hide=False,
                mute=False,
                bl_rna=SimpleNamespace(properties=[]),
                inputs=[],
                outputs=[SimpleNamespace(default_value=value)],
            )

        for kind, value, default in (("RGB", (0.5, 0.0, 0.0, 1.0), (0.5, 0.5, 0.5, 1.0)), ("VALUE", 0.2, 0.5)):
            copy = node(kind, default)
            self.recipe._copy_node_state(node(kind, value), copy)  # noqa: SLF001
            self.assertEqual(copy.outputs[0].default_value, value)

    def test_glass_mixed_with_a_principled_is_left_alone(self) -> None:
        """The Principled BSDF is what gets exported there."""
        self._material(self._glass_mix("BSDF_PRINCIPLED"))
        self.assertEqual(self.recipe._convert_glass_shaders(), 0)  # noqa: SLF001

    def test_only_bump_displacement_is_dropped(self) -> None:
        """Materials that really displace keep their height."""
        for method, dropped in (("BUMP", 1), ("BOTH", 0), ("DISPLACEMENT", 0)):
            with self.subTest(method=method):
                material = self._material(_node("BSDF_PRINCIPLED", "shader"), displacement_method=method)
                self.assertEqual(self.recipe._drop_bump_only_displacement(), dropped)  # noqa: SLF001
                output = next(iter(material.node_tree.nodes))
                self.assertEqual(output.inputs["Displacement"].is_linked, not dropped)

    def test_vertex_color_attribute(self) -> None:
        """Only a linked mesh attribute that fits vertex colours is chosen."""
        types = {"Col": "BYTE_COLOR", "mask": "FLOAT", "dir": "FLOAT_VECTOR"}
        mesh = SimpleNamespace(attributes={name: SimpleNamespace(data_type=kind) for name, kind in types.items()})
        self.recipe.bpy = SimpleNamespace(data=SimpleNamespace(meshes=[SimpleNamespace(attributes={}), mesh]))
        for name, used, source, expected in (
            ("Col", "Fac", "GEOMETRY", "Col"),
            ("mask", "Fac", "GEOMETRY", "mask"),
            ("Col", "Alpha", "GEOMETRY", ""),
            ("Col", "", "GEOMETRY", ""),
            ("Col", "Fac", "OBJECT", ""),
            ("dir", "Vector", "GEOMETRY", ""),
            ("missing", "Fac", "GEOMETRY", ""),
        ):
            with self.subTest(name=name, used=used, source=source):
                outputs = [SimpleNamespace(name=used or "Fac", is_linked=bool(used))]
                node = SimpleNamespace(type="ATTRIBUTE", attribute_type=source, attribute_name=name, outputs=outputs)
                material = SimpleNamespace(node_tree=SimpleNamespace(nodes=[node]))
                self.assertEqual(self.recipe._vertex_color_attribute(material), expected)  # noqa: SLF001


class PrincipledInputsTest(unittest.TestCase):
    """Blender 4 Principled BSDF inputs in the MaterialX exporter."""

    def setUp(self) -> None:
        """Load the exporter without Blender and MaterialX."""
        path = RECIPE.parent / "bk_mtlx" / "blender_materialx_exporter.py"
        spec = importlib.util.spec_from_file_location("bk_test_mtlx_exporter", path)
        if spec is None or spec.loader is None:
            raise ImportError(path)
        self.exporter = importlib.util.module_from_spec(spec)
        stubs = {"bpy": mock.MagicMock(), "materialx_library_core": mock.MagicMock()}
        with mock.patch.dict(sys.modules, stubs), mock.patch("logging.Logger.exception"):
            spec.loader.exec_module(self.exporter)

    def test_renamed_weights_are_mapped(self) -> None:
        """Blender 4 renamed the weights; both names reach the same MaterialX input."""
        schema = {row["blender"]: row["mtlx"] for row in self.exporter.NODE_SCHEMAS["PRINCIPLED_BSDF"]}
        for name in ("Coat", "Sheen", "Subsurface", "Transmission"):
            self.assertEqual(schema[f"{name} Weight"], schema[name])
        self.assertEqual(schema["Coat Tint"], "coat_color")

    def test_specular_level(self) -> None:
        """0.5 is neutral, less weakens the reflection and more raises the IOR."""
        convert = self.exporter._specular_from_ior_level  # noqa: SLF001
        self.assertEqual(convert(0.5, 1.5), (1.0, 1.5))
        self.assertEqual(convert(0.0, 1.5), (0.0, 1.5))
        self.assertEqual(convert(0.25, 1.4), (0.5, 1.4))
        specular, ior = convert(1.0, 1.5)
        self.assertEqual(specular, 1.0)
        self.assertAlmostEqual(((ior - 1) / (ior + 1)) ** 2, 0.08)

    def test_ramp_keeps_every_stop(self) -> None:
        """Each stop counts, and unused ones repeat the last colour."""
        black, red, blue = [0, 0, 0, 1], [1, 0, 0, 1], [0, 0, 1, 1]
        stops = [(0.0, black), (0.5, red), (0.75, blue)]
        count, padded = self.exporter._ramp_stops(stops)  # noqa: SLF001
        self.assertEqual(count, 3)
        self.assertEqual(padded, stops + [(1.0, blue)] * 7)
        self.assertEqual(self.exporter._ramp_stops(stops[:1])[0], 2)  # noqa: SLF001

    def _resting(self, node: SimpleNamespace, output: str = "Result") -> list | None:
        """The resting value of a node's output."""

        def resolve(socket: SimpleNamespace) -> tuple:
            if not socket.links:
                return "value", socket.default_value, None
            source = socket.links[0].from_socket
            return "node", source.node, SimpleNamespace(name=names.get(source.node.name, "Color"))

        names = {"geometry": "Normal", "bevel": "Normal"}
        top = SimpleNamespace(links=[SimpleNamespace(from_socket=node.out)])
        names[node.name] = output
        return self.exporter._resting_value(resolve, top)  # noqa: SLF001

    def test_edge_wear_mask_rests(self) -> None:
        """An edge mask is constant on flat surfaces; one driven by a texture or the view angle is unknown."""
        geometry, bevel = _node("NEW_GEOMETRY", "geometry"), _node("BEVEL", "bevel")
        edges = _node("MIX", "edges", {"Factor": 1.0, "A": geometry, "B": bevel}, blend_type="DIFFERENCE")
        self.assertEqual(self._resting(edges), [0.0, 0.0, 0.0])
        invert = SimpleNamespace(evaluate=lambda x: (1 - x, 1 - x, 1 - x, 1))
        ramp = _node("VALTORGB", "ramp", {"Factor": edges}, color_ramp=invert)
        self.assertEqual(self._resting(ramp, "Color"), [1.0, 1.0, 1.0])
        for kind in ("TEX_IMAGE", "LAYER_WEIGHT"):
            unknown = _node("MIX", "mask", {"Factor": 1.0, "A": edges, "B": _node(kind, "x")}, blend_type="ADD")
            self.assertIsNone(self._resting(unknown))
        off = _node("MIX", "off", {"Factor": 0.0, "A": edges, "B": _node("TEX_IMAGE", "x")}, blend_type="ADD")
        self.assertEqual(self._resting(off), [0.0, 0.0, 0.0])

    def _expr(self, *sockets: object) -> tuple[mock.MagicMock, list]:
        """An expression with these input values; returns it and the list its nodes are added to."""
        added = []

        def add(nodedef: str, label: str, inputs: dict) -> tuple[str, str]:
            added.append((nodedef, inputs))
            return (label, "out")

        expr = mock.MagicMock()
        expr.builder = SimpleNamespace()
        expr.socket = lambda index, _type: sockets[index]
        expr.named = lambda _name, _type: sockets[0]
        expr.plus, expr.minus, expr.mul = (lambda a, b: a + b), (lambda a, b: a - b), (lambda a, b: a * b)
        expr.add = add
        return expr, added

    def test_ambient_occlusion_is_open(self) -> None:
        """Ambient Occlusion gives its colour and full light instead of the magenta placeholder."""
        expr, added = self._expr([1.0, 1.0, 1.0])
        color = self.exporter._map_ambient_occlusion(expr)  # noqa: SLF001
        self.assertEqual(added[0], ("ND_constant_color3", {"value": [1.0, 1.0, 1.0]}))
        self.assertEqual(expr.builder.output_aliases, {(color[0], "AO"): ("ao", "out")})
        expr, added = self._expr(("paint", "out"))
        self.exporter._map_ambient_occlusion(expr)  # noqa: SLF001
        self.assertEqual(added[0], ("ND_multiply_color3FA", {"in1": ("paint", "out"), "in2": 1.0}))

    def test_bright_contrast(self) -> None:
        """The colour is scaled by the contrast and shifted by brightness less half the contrast."""
        expr, added = self._expr(("paint", "out"), 0.3, 0.2)
        self.exporter._map_bright_contrast(expr)  # noqa: SLF001
        self.assertEqual(added[0][1], {"in1": ("paint", "out"), "in2": 1.2})
        self.assertAlmostEqual(added[1][1]["in2"], 0.2)
        self.assertEqual(added[2], ("ND_max_color3FA", {"in1": ("offset", "out"), "in2": 0.0}))

    def test_bevel_keeps_the_normal(self) -> None:
        """A linked normal goes through; otherwise shading normals may leave the surface's own unconnected."""
        expr, _added = self._expr(("bump", "out"))
        with mock.patch.object(self.exporter, "_socket_index", return_value=0):
            expr.linked = lambda _index: True
            self.assertEqual(self.exporter._map_bevel(expr), ("bump", "out"))  # noqa: SLF001
            expr.linked = lambda _index: False
            self.exporter._map_bevel(expr)  # noqa: SLF001
        self.assertEqual(expr.builder.plain_normals, {"normal"})

    def _curves(self, combined: object, color: object, factor: object) -> tuple[object, list]:
        """Map an RGB Curves node whose combined curve is *combined*; return the result and the added nodes."""
        added = []

        def add(nodedef: str, _label: str, inputs: dict) -> tuple[str, str]:
            added.append((nodedef, inputs))
            return (f"n{len(added)}", "out")

        expr = mock.MagicMock()
        expr.node.mapping.curves = [lambda x: x, lambda x: x, lambda x: x, combined]
        expr.node.mapping.evaluate = lambda curve, x: curve(x)
        expr.socket = lambda index, _type: (factor, color)[index]
        expr.add = add
        return self.exporter._map_curve_rgb(expr), added  # noqa: SLF001

    def test_straight_rgb_curves_pass_the_color(self) -> None:
        """The colour goes through, never the factor."""
        result, added = self._curves(lambda x: x, ("paint", "out"), ("angle", "out"))
        self.assertEqual((result, added), (("paint", "out"), []))

    def test_rgb_curves_are_baked(self) -> None:
        """Each channel gets a ramp, blended with the colour by the factor; plain colours are computed."""
        _result, added = self._curves(lambda x: x * x, ("paint", "out"), ("angle", "out"))
        ramps = [inputs for nodedef, inputs in added if nodedef == "ND_ramp"]
        self.assertEqual(len(ramps), 3)
        self.assertAlmostEqual(ramps[0]["color4"][0], (3 / 9) ** 2)
        self.assertEqual(added[-1][0], "ND_mix_color3")
        self.assertEqual((added[-1][1]["bg"], added[-1][1]["mix"]), (("paint", "out"), ("angle", "out")))
        _result, added = self._curves(lambda x: x * x, [0.5, 1.0, 0.0], 1.0)
        self.assertEqual(added, [("ND_constant_color3", {"value": [0.25, 1.0, 0.0]})])

    def test_undriven_ramp_is_one_color(self) -> None:
        """A ramp with nothing connected becomes the colour at its own factor."""
        ramp = SimpleNamespace(evaluate=lambda x: (x, 0.0, 0.0, 1.0))
        builder = mock.MagicMock()
        self.exporter.NodeMapper.map_color_ramp(_node("VALTORGB", "r", {"Fac": 0.25}, color_ramp=ramp), builder, {}, {})
        builder.add_node.assert_called_once_with("constant", "colorramp_r", "color4", value=[0.25, 0.0, 0.0, 1.0])

    def test_math_operands(self) -> None:
        """Multiply Add uses all three values, and comparisons return 0 or 1."""
        sockets = [SimpleNamespace(identifier=name) for name in ("Value", "Value_001", "Value_002")]
        expr = mock.MagicMock()
        expr.node.inputs = sockets
        expr.socket = lambda index, _type: (2.0, 3.0, 4.0)[index]
        expr.mul, expr.plus = (lambda a, b: a * b), (lambda a, b: a + b)
        expr.add = lambda _nodedef, _label, inputs: inputs
        expr.node.operation = "MULTIPLY_ADD"
        self.assertEqual(self.exporter._map_math_expr(expr), 10.0)  # noqa: SLF001
        expr.node.operation = "GREATER_THAN"
        greater = {"value1": 2.0, "value2": 3.0, "in1": 1.0, "in2": 0.0}
        self.assertEqual(self.exporter._map_math_expr(expr), greater)  # noqa: SLF001
        expr.node.operation = "LESS_THAN"
        self.assertEqual(self.exporter._map_math_expr(expr), {**greater, "value1": 3.0, "value2": 2.0})  # noqa: SLF001

    def test_unreal_attribute_reads_vertex_colors(self) -> None:
        """The chosen attribute is decoded from the vertex colours; others are still read by name."""
        for kind, chosen, result in (
            ("color4", "Col", "decoded"),
            ("float", "Col", "value"),
            ("float", "", "attribute"),
        ):
            with self.subTest(kind=kind, chosen=chosen):
                expr, added = mock.MagicMock(), {}
                expr.builder = SimpleNamespace(vertex_color=chosen)
                expr.node.attribute_name = "Col"
                expr.node.outputs = [SimpleNamespace(name="Fac", is_linked=True)]
                expr.add = lambda _nodedef, label, inputs, added=added: added.update({label: inputs}) or (label, "out")
                with mock.patch.object(self.exporter, "_mesh_attribute_type", return_value=kind):
                    self.assertEqual(self.exporter._map_attribute(expr), (result, "out"))  # noqa: SLF001
                self.assertEqual("attribute" in added, not chosen)
                if chosen:
                    self.assertEqual(added["decoded"], {"in1": ("vertex_color", "out"), "in2": 2.2})
                if kind == "color4":
                    aliases = expr.builder.output_aliases
                    self.assertEqual(aliases[("decoded", "Fac")], ("average", "out"))

    def test_backfacing_compares_normal_and_view(self) -> None:
        """Backfacing is the side facing the viewer; other Geometry outputs stay the position."""
        for used, aliased in (({"Backfacing"}, False), ({"Backfacing", "Position"}, True), ({"Position"}, False)):
            with self.subTest(used=used):
                expr, added = mock.MagicMock(), {}
                expr.builder = SimpleNamespace(add_stored=lambda _kind, _name: None)
                names = ("Position", "Backfacing")
                expr.node.outputs = [SimpleNamespace(name=name, is_linked=name in used) for name in names]
                expr.add = lambda _nodedef, label, inputs, added=added: added.update({label: inputs}) or (label, "out")
                result = self.exporter._map_geometry(expr)  # noqa: SLF001
                self.assertEqual(result[0], "position" if "Position" in used else "backfacing")
                if "Backfacing" in used:
                    self.assertEqual(added["cos"], {"in1": ("normal", "out"), "in2": ("view", "out")})
                    self.assertEqual((added["normal"], added["view"]), ({"space": "world"}, {"space": "world"}))
                    expected = {"value1": ("cos", "out"), "value2": 0.0, "in1": 1.0, "in2": 0.0}
                    self.assertEqual(added["backfacing"], expected)
                aliases = {("position", "Backfacing"): ("backfacing", "out")} if aliased else {}
                self.assertEqual(getattr(expr.builder, "output_aliases", {}), aliases)

    def _builder(self, stored_types: list[str]) -> SimpleNamespace:
        """Fake builder that records the nodes added by the real ``add_stored``."""
        builder = SimpleNamespace(stored_types=stored_types, stored={}, added=[], connect_source=mock.Mock())
        builder.add_defined_node = lambda nodedef, name, **values: builder.added.append((nodedef, values)) or name
        builder.add_stored = lambda kind, name: self.exporter.MaterialXBuilder.add_stored(builder, kind, name)
        return builder

    def test_stored_values_never_share_a_type(self) -> None:
        """Maya mixes up attributes of one type, so each gets its own and the third gets none."""
        builder = self._builder(["vector3", "color4"])
        names = [builder.add_stored(kind, kind) for kind in ("world", "object", "normal", "world")]
        self.assertEqual(names, ["world", "object", None, "world"])
        read = [(nodedef, values["geomprop"]) for nodedef, values in builder.added if values]
        world = ("ND_geompropvalue_vector3", "bk_position")
        self.assertEqual(read, [world, ("ND_geompropvalue_color4", "bk_object_position4"), world])

    def test_position_falls_back_to_materialx(self) -> None:
        """Materials whose meshes store nothing use MaterialX's own position."""
        for types, expected in ((["vector3"], ("position_Geometry", "out")), ([], ("ND_position_vector3", {}))):
            with self.subTest(types=types):
                expr = SimpleNamespace(builder=self._builder(types), node=SimpleNamespace(name="Geometry"))
                expr.add = lambda nodedef, _label, inputs: (nodedef, inputs)
                self.assertEqual(self.exporter._position(expr, "world"), expected)  # noqa: SLF001

    def test_recipe_writes_the_attributes_materials_read(self) -> None:
        """The recipe finds every stored attribute the exporter can ask for, and nothing else."""
        recipe = _load_recipe()
        suffixes = self.exporter._STORED_TYPES.values()  # noqa: SLF001
        names = [base + suffix for base in self.exporter.STORED_PRIMVARS.values() for suffix in suffixes]
        ports = "".join(f'<input name="geomprop" type="string" value="{name}" />' for name in ("Col", *names))
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "m.mtlx"
            path.write_text(f"<materialx><geompropvalue>{ports}</geompropvalue></materialx>", encoding="utf-8")
            self.assertEqual(recipe._position_attributes(str(path)), names)  # noqa: SLF001


class UnrealGlassTest(unittest.TestCase):
    """Opacity of transmissive surfaces exported for Unreal."""

    def setUp(self) -> None:
        """Load the recipe with logging silenced and prepare a scratch folder."""
        self.recipe = _load_recipe()
        self.recipe.log = lambda _msg: None
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.path = Path(tmp.name) / "glass.mtlx"

    def _opacity(self, *inputs: str) -> tuple[int, str | None]:
        ports = "".join(f"<input {attrs} />" for attrs in inputs)
        self.path.write_text(
            f'<materialx version="1.39"><standard_surface name="s" type="surfaceshader">{ports}'
            "</standard_surface></materialx>",
            encoding="utf-8",
        )
        changed = self.recipe._open_mtlx_glass_for_unreal(str(self.path))  # noqa: SLF001
        port = ET.parse(self.path).getroot().find(".//input[@name='opacity']")  # noqa: S314
        return changed, None if port is None else port.get("value")

    def test_glass_becomes_see_through(self) -> None:
        """Clear glass opens up by its transmission, also when the file has no opacity."""
        clear = 'name="transmission" type="float" value="1"'
        solid = 'name="opacity" type="color3" value="1,1,1"'
        self.assertEqual(self._opacity(clear, solid), (1, "0,0,0"))
        self.assertEqual(self._opacity(clear), (1, "0,0,0"))
        partial = 'name="transmission" type="float" value="0.75"'
        self.assertEqual(self._opacity(partial, solid), (1, "0.25,0.25,0.25"))
        cutout = 'name="opacity" type="color3" value="0.5,0.5,0.5"'
        self.assertEqual(self._opacity(partial, cutout), (1, "0.125,0.125,0.125"))

    def test_tinted_glass_keeps_its_colour(self) -> None:
        """The more light a tint blocks, the more of the glass stays visible."""
        clear = 'name="transmission" type="float" value="1"'
        red = 'name="transmission_color" type="color3" value="0.8,0.02,0.1"'
        self.assertEqual(self._opacity(clear, red), (1, "0.98,0.98,0.98"))
        white = 'name="transmission_color" type="color3" value="1,1,1"'
        self.assertEqual(self._opacity(clear, white), (1, "0,0,0"))
        textured = 'name="transmission_color" type="color3" nodename="n"'
        self.assertEqual(self._opacity(clear, textured), (0, None))

    def test_other_surfaces_are_left_alone(self) -> None:
        """Solid materials and textured inputs keep their opacity."""
        solid = 'name="opacity" type="color3" value="1,1,1"'
        self.assertEqual(self._opacity('name="transmission" type="float" value="0"', solid), (0, "1,1,1"))
        self.assertEqual(self._opacity(solid), (0, "1,1,1"))
        self.assertEqual(self._opacity('name="transmission" type="float" nodename="n"', solid), (0, "1,1,1"))
        textured = 'name="opacity" type="color3" nodename="n"'
        self.assertEqual(self._opacity('name="transmission" type="float" value="1"', textured), (0, None))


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


class ScatteredInstancesTest(unittest.TestCase):
    """Objects scattered by particle systems and Geometry Nodes."""

    def setUp(self) -> None:
        """Load the recipe with logging silenced."""
        self.recipe = _load_recipe()
        self.recipe.log = lambda _msg: None

    def _scene(self, *objects: SimpleNamespace) -> None:
        self.recipe.bpy = SimpleNamespace(context=SimpleNamespace(scene=SimpleNamespace(objects=list(objects))))

    def test_scene_without_scatter_is_not_evaluated(self) -> None:
        """Plain meshes need no depsgraph evaluation (the fake bpy has none)."""
        self._scene(SimpleNamespace(type="MESH", modifiers=[SimpleNamespace(type="BEVEL")]))
        self.assertEqual(self.recipe._collect_scattered_instances(), [])  # noqa: SLF001

    def test_every_rendered_particle_is_shown(self) -> None:
        """The export evaluates the viewport, which may show only part of the particles."""
        settings = SimpleNamespace(display_percentage=10, child_percent=5, rendered_child_count=100)
        modifier = SimpleNamespace(
            type="PARTICLE_SYSTEM",
            show_viewport=False,
            show_render=True,
            particle_system=SimpleNamespace(settings=settings),
        )
        self.recipe._show_all_particles(SimpleNamespace(modifiers=[modifier]))  # noqa: SLF001
        self.assertTrue(modifier.show_viewport)
        self.assertEqual((settings.display_percentage, settings.child_percent), (100, 100))

    def test_no_instances_leaves_the_file_alone(self) -> None:
        """Nothing is opened when nothing was scattered."""
        count = self.recipe._author_usd_instances("missing.usd", [], point_instancer=False)  # noqa: SLF001
        self.assertEqual(count, 0)


if __name__ == "__main__":
    unittest.main()
