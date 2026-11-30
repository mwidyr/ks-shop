-- SEO Settings (Website > SEO Settings): same access as Theme & Appearance at first. Values live in store_settings (seo_* keys).
INSERT INTO role_tab_access (role_name, tab_key, access_level)
SELECT role_name, 'website_seo', access_level FROM role_tab_access WHERE tab_key = 'theme'
ON CONFLICT (role_name, tab_key) DO NOTHING;
