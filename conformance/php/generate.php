<?php

// Runs every case in ../cases through stevebauman/location and writes ../fixtures/<group>.json with a
// provenance header.

declare(strict_types=1);

require __DIR__ . '/vendor/autoload.php';
require __DIR__ . '/mmdb_builder.php';

use Illuminate\Config\Repository as ConfigRepository;
use Illuminate\Container\Container;
use Illuminate\Events\Dispatcher;
use Illuminate\Http\Client\Factory as HttpFactory;
use Illuminate\Http\Request as IlluminateRequest;
use Illuminate\Support\Facades\Facade;
use Illuminate\Support\Facades\Http;
use Stevebauman\Location\Drivers\Cloudflare;
use Stevebauman\Location\Drivers\Driver;
use Stevebauman\Location\Drivers\GeoPlugin;
use Stevebauman\Location\Drivers\HttpDriver;
use Stevebauman\Location\Drivers\Ip2locationio;
use Stevebauman\Location\Drivers\IpApi;
use Stevebauman\Location\Drivers\IpApiPro;
use Stevebauman\Location\Drivers\IpData;
use Stevebauman\Location\Drivers\IpInfo;
use Stevebauman\Location\Drivers\IpInfoLite;
use Stevebauman\Location\Drivers\Kloudend;
use Stevebauman\Location\Drivers\LocalMaxMindDatabase;
use Stevebauman\Location\Drivers\MaxMind;
use Stevebauman\Location\Exceptions\DriverDoesNotExistException;
use Stevebauman\Location\Facades\Location;
use Stevebauman\Location\LocationManager;
use Stevebauman\Location\LocationRequest;
use Stevebauman\Location\Position;

// Minimal container harness for Laravel facades & helpers (config(), app(), request()).
final class ConformanceApp extends Container
{
    public function databasePath(string $path = ''): string
    {
        return sys_get_temp_dir() . '/location-conformance-db' . ($path !== '' ? '/' . ltrim($path, '/') : '');
    }
}

$app = new ConformanceApp();
Container::setInstance($app);
Facade::setFacadeApplication($app);

if (! function_exists('app')) {
    function app($abstract = null, array $parameters = [])
    {
        $instance = Container::getInstance();
        if (is_null($abstract)) {
            return $instance;
        }
        return $instance->make($abstract, $parameters);
    }
}

if (! function_exists('config')) {
    function config($key = null, $default = null)
    {
        /** @var ConfigRepository $cfg */
        $cfg = Container::getInstance()->make('config');
        if (is_null($key)) {
            return $cfg;
        }
        if (is_array($key)) {
            $cfg->set($key);
            return null;
        }
        return $cfg->get($key, $default);
    }
}

if (! function_exists('request')) {
    function request($key = null, $default = null)
    {
        /** @var IlluminateRequest $req */
        $req = Container::getInstance()->make('request');
        if (is_null($key)) {
            return $req;
        }
        return $req->input($key, $default);
    }
}

if (! function_exists('database_path')) {
    function database_path(string $path = ''): string
    {
        /** @var ConformanceApp $inst */
        $inst = Container::getInstance();
        return $inst->databasePath($path);
    }
}

$baseLocationConfig = require __DIR__ . '/vendor/stevebauman/location/config/location.php';

/**
 * Reset container bindings and config before each case.
 *
 * @param array<string, mixed> $overrides
 */
function resetEnv(ConformanceApp $app, array $baseConfig, array $overrides = [], ?string $remoteAddr = null, array $headers = []): void
{
    Facade::clearResolvedInstances();
    HttpDriver::resolveHttpBy(static fn ($http) => $http);

    $cfg = new ConfigRepository(['location' => $baseConfig]);
    foreach ($overrides as $k => $v) {
        $cfg->set($k, $v);
    }
    $app->instance('config', $cfg);
    $app->instance('events', new Dispatcher($app));
    $app->instance('http', new HttpFactory($app->make('events')));
    $app->instance(HttpFactory::class, $app->make('http'));

    $server = ['REMOTE_ADDR' => $remoteAddr ?? '192.0.2.1'];
    foreach ($headers as $name => $value) {
        $server['HTTP_' . strtoupper(str_replace('-', '_', $name))] = $value;
    }
    $req = IlluminateRequest::create('/', 'GET', [], [], [], $server);
    $app->instance('request', $req);

    $app->singleton(LocationManager::class, static fn () => new LocationManager());
    $app->bind(LocalMaxMindDatabase::class, static function ($app) {
        $config = $app['config'];
        return new LocalMaxMindDatabase(
            path: $config->get('location.maxmind.local.path', $app->databasePath('maxmind/GeoLite2-City.mmdb')),
            disk: null,
            storagePath: $config->get('location.maxmind.storage.path', 'maxmind/GeoLite2-City.mmdb'),
            ttl: (int) $config->get('location.maxmind.storage.ttl', 3600),
        );
    });
}

function driverClass(string $short): string
{
    return match ($short) {
        'ip_api' => IpApi::class,
        'ip_api_pro' => IpApiPro::class,
        'ip_info' => IpInfo::class,
        'ip_info_lite' => IpInfoLite::class,
        'ip_data' => IpData::class,
        'ip2locationio' => Ip2locationio::class,
        'geo_plugin' => GeoPlugin::class,
        'kloudend' => Kloudend::class,
        'cloudflare' => Cloudflare::class,
        'maxmind' => MaxMind::class,
        default => $short,
    };
}

function shortDriverName(string $class): string
{
    return match ($class) {
        IpApi::class => 'ip_api',
        IpApiPro::class => 'ip_api_pro',
        IpInfo::class => 'ip_info',
        IpInfoLite::class => 'ip_info_lite',
        IpData::class => 'ip_data',
        Ip2locationio::class => 'ip2locationio',
        GeoPlugin::class => 'geo_plugin',
        Kloudend::class => 'kloudend',
        Cloudflare::class => 'cloudflare',
        MaxMind::class => 'maxmind',
        default => $class,
    };
}

/** @return array<string, mixed>|false */
function serializePosition(Position|false $pos): array|false
{
    if ($pos === false) {
        return false;
    }
    $arr = $pos->toArray();
    if (isset($arr['driver']) && is_string($arr['driver'])) {
        $arr['driver_class'] = $arr['driver'];
        $arr['driver'] = shortDriverName($arr['driver']);
    }
    ksort($arr);
    return $arr;
}

/**
 * @param array<string, mixed> $case
 */
function dispatch(ConformanceApp $app, array $baseConfig, array $case): mixed
{
    $fn = $case['fn'];

    if ($fn === 'position.make') {
        $pos = Position::make($case['attributes'] ?? []);
        $arr = $pos->toArray();
        ksort($arr);
        return [
            'is_empty' => $pos->isEmpty(),
            'array' => $arr,
        ];
    }

    if ($fn === 'position.is_empty') {
        $pos = Position::make($case['attributes'] ?? []);
        return ['is_empty' => $pos->isEmpty()];
    }

    if ($fn === 'driver.url') {
        resetEnv($app, $baseConfig, $case['config'] ?? []);
        $cls = driverClass($case['driver']);
        /** @var HttpDriver $driver */
        $driver = new $cls();
        return ['url' => $driver->url($case['ip'])];
    }

    if ($fn === 'http.lookup') {
        $cfg = $case['config'] ?? [];
        if (isset($cfg['location.driver'])) {
            $cfg['location.driver'] = driverClass($cfg['location.driver']);
        }
        if (isset($cfg['location.fallbacks'])) {
            $cfg['location.fallbacks'] = array_map('driverClass', $cfg['location.fallbacks']);
        }
        $cfg['location.testing.enabled'] = $cfg['location.testing.enabled'] ?? false;

        resetEnv($app, $baseConfig, $cfg, $case['remote_addr'] ?? null, $case['headers'] ?? []);

        $responses = $case['http_responses'] ?? [];
        $httpMap = [];
        foreach ($responses as $pattern => $resp) {
            $status = (int) ($resp['status'] ?? 200);
            $body = $resp['body'] ?? '';
            if (is_array($body)) {
                $httpMap[$pattern] = Http::response($body, $status);
            } else {
                $httpMap[$pattern] = Http::response((string) $body, $status);
            }
        }
        Http::fake($httpMap);

        $ip = array_key_exists('ip', $case) ? $case['ip'] : null;
        $pos = Location::get($ip);
        return ['position' => serializePosition($pos)];
    }

    if ($fn === 'cloudflare.lookup') {
        $cfg = [
            'location.driver' => Cloudflare::class,
            'location.fallbacks' => array_map('driverClass', $case['fallbacks'] ?? []),
            'location.testing.enabled' => false,
        ];
        resetEnv($app, $baseConfig, $cfg, $case['remote_addr'] ?? '192.0.2.1', $case['headers'] ?? []);
        if (! empty($case['http_responses'])) {
            $httpMap = [];
            foreach ($case['http_responses'] as $pattern => $resp) {
                $httpMap[$pattern] = Http::response($resp['body'] ?? [], (int) ($resp['status'] ?? 200));
            }
            Http::fake($httpMap);
        }
        $pos = Location::get($case['ip'] ?? null);
        return ['position' => serializePosition($pos)];
    }

    if ($fn === 'manager.driver_not_found') {
        resetEnv($app, $baseConfig, [
            'location.driver' => $case['driver'],
            'location.fallbacks' => [],
        ]);
        try {
            Location::get($case['ip'] ?? '192.0.2.1');
            return ['error' => null];
        } catch (DriverDoesNotExistException $e) {
            return [
                'error_class' => $e::class,
                'message' => $e->getMessage(),
            ];
        }
    }

    if ($fn === 'manager.drivers') {
        resetEnv($app, $baseConfig, [
            'location.driver' => driverClass($case['driver']),
            'location.fallbacks' => array_map('driverClass', $case['fallbacks'] ?? []),
        ]);
        return [
            'drivers' => array_map(
                static fn (Driver $d) => shortDriverName($d::class),
                Location::drivers(),
            ),
        ];
    }

    if ($fn === 'manager.resolve_request_using') {
        resetEnv($app, $baseConfig, [
            'location.driver' => Cloudflare::class,
            'location.fallbacks' => [],
            'location.testing.enabled' => false,
        ]);
        $customIp = $case['custom_ip'];
        $customHeaders = $case['custom_headers'] ?? [];
        Location::resolveRequestUsing(static function () use ($customIp, $customHeaders) {
            $server = ['REMOTE_ADDR' => $customIp];
            foreach ($customHeaders as $name => $value) {
                $server['HTTP_' . strtoupper(str_replace('-', '_', $name))] = $value;
            }
            return LocationRequest::createFrom(IlluminateRequest::create('/', 'GET', [], [], [], $server));
        });
        $pos = Location::get();
        return ['position' => serializePosition($pos)];
    }

    if ($fn === 'manager.total_timeout') {
        $captured = [];
        resetEnv($app, $baseConfig, [
            'location.driver' => IpApi::class,
            'location.fallbacks' => [IpInfo::class, GeoPlugin::class],
            'location.http' => $case['http'] ?? ['timeout' => 3, 'connect_timeout' => 3],
            'location.total_timeout' => $case['total_timeout'],
            'location.testing.enabled' => false,
        ]);
        HttpDriver::resolveHttpBy(static function ($http) use (&$captured) {
            $captured[] = $http->getOptions();
            return $http;
        });
        Http::fake(static fn () => Http::response('', 500));

        $pos = Location::get($case['ip'] ?? '192.0.2.10');
        return [
            'position' => serializePosition($pos),
            'calls' => count($captured),
            'first_timeout_le_budget' => isset($captured[0]['timeout']) && $case['total_timeout'] !== null
                ? ($captured[0]['timeout'] > 0 && $captured[0]['timeout'] <= (float) $case['total_timeout'])
                : null,
            'first_connect_le_budget' => isset($captured[0]['connect_timeout']) && $case['total_timeout'] !== null
                ? ($captured[0]['connect_timeout'] > 0 && $captured[0]['connect_timeout'] <= (float) $case['total_timeout'])
                : null,
            'exact_options' => $case['total_timeout'] === null ? $captured : null,
        ];
    }

    if ($fn === 'fake.lookup') {
        resetEnv($app, $baseConfig, ['location.testing.enabled' => false]);
        $map = [];
        foreach ($case['responses'] ?? [] as $pattern => $attrs) {
            $map[$pattern] = Position::make($attrs);
        }
        Location::fake($map);
        $ip = array_key_exists('ip', $case) ? $case['ip'] : null;
        $pos = Location::get($ip);
        return ['position' => serializePosition($pos)];
    }

    if ($fn === 'maxmind.local') {
        $builder = new SyntheticMmdbBuilder();
        foreach ($case['entries'] as $cidr => $record) {
            $builder->insert($cidr, $record);
        }
        $dbType = $case['database_type'] ?? 'GeoLite2-City';
        $dbBytes = $builder->build($dbType, $case['db_languages'] ?? ['en', 'de']);
        $tmpFile = tempnam(sys_get_temp_dir(), 'mmdb-conf-') . '.mmdb';
        file_put_contents($tmpFile, $dbBytes);

        try {
            $cfg = [
                'location.driver' => MaxMind::class,
                'location.fallbacks' => [],
                'location.testing.enabled' => false,
                'location.maxmind.web.enabled' => false,
                'location.maxmind.local.type' => $case['local_type'] ?? 'city',
                'location.maxmind.local.path' => $tmpFile,
            ];
            if (array_key_exists('locales', $case)) {
                $cfg['location.maxmind.web.locales'] = $case['locales'];
            }
            resetEnv($app, $baseConfig, $cfg);
            $pos = Location::get($case['ip']);
            return ['position' => serializePosition($pos)];
        } finally {
            @unlink($tmpFile);
            @unlink(substr($tmpFile, 0, -5));
        }
    }

    if ($fn === 'maxmind.locales') {
        resetEnv($app, $baseConfig, [
            'location.maxmind.web.locales' => $case['locales'],
        ]);
        $driver = new class extends MaxMind {
            public function exposedLocales(): array
            {
                return $this->getLocales();
            }
        };
        return ['locales' => $driver->exposedLocales()];
    }

    throw new InvalidArgumentException("unknown fn {$fn}");
}

$casesDir = dirname(__DIR__) . '/cases';
$outDir = dirname(__DIR__) . '/fixtures';
@mkdir($outDir, 0o755, true);

$installed = json_decode((string) file_get_contents(__DIR__ . '/vendor/composer/installed.json'), true);
$versions = [];
foreach ($installed['packages'] ?? $installed as $package) {
    $versions[$package['name']] = $package['version'];
}
ksort($versions);

$files = glob($casesDir . '/*.json') ?: [];
sort($files);

foreach ($files as $file) {
    $group = basename($file, '.json');
    $cases = json_decode((string) file_get_contents($file), true, flags: JSON_THROW_ON_ERROR);
    $out = [];
    foreach ($cases['cases'] as $case) {
        $out[] = ['id' => $case['id'], 'out' => dispatch($app, $baseLocationConfig, $case)];
    }
    $fixture = [
        'generated_by' => [
            'generator' => 'conformance/php/generate.php',
            'php' => PHP_VERSION,
            'packages' => $versions,
        ],
        'group' => $group,
        'cases' => $out,
    ];
    file_put_contents(
        "$outDir/$group.json",
        json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE) . "\n"
    );
}
