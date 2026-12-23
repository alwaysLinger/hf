<?php
declare(strict_types=1);
$db = new PDO('sqlite:' . getenv('DB_PATH'));
$db->setAttribute(PDO::ATTR_ERRMODE, PDO::ERRMODE_EXCEPTION);
$db->exec(file_get_contents(__DIR__ . '/schema.sql'));
