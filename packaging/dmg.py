# What the disk image looks like when it opens, for dmgbuild.
import os
app = defines["app"]
files = [app]
symlinks = {"Applications": "/Applications"}
format = "UDZO"
icon = defines["icon"]
background = "packaging/dmg.png"  # and dmg@2x.png beside it
window_rect = ((300, 200), (640, 420 + 28))
default_view = "icon-view"
show_status_bar = show_tab_view = show_toolbar = show_pathbar = show_sidebar = False
icon_size, text_size = 112, 13
icon_locations = {os.path.basename(app): (170, 190), "Applications": (470, 190)}
hide_extensions = [os.path.basename(app)]
