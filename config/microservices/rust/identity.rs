use domain::{
    groups::service::community_groups, payments::service::payment_simulator_registration_client,
};
use myscoutee_base::{
    common::bootstrap::{Databases, Error},
    domain::{accounts, chat, localization, media, notifications, platform},
};
use product::common;
use product::domain;

pub const DEFAULT_APK: i32 = 1;

pub async fn register(db: &Databases) -> Result<super::Assembly, Error> {
    for database in std::iter::once(&db.real).chain((!db.shared).then_some(&db.demo)) {
        domain::accounts::repository::contact_chat_access_operations::ensure_indexes(database)
            .await?;
        domain::administration::service::admin_telemetry_batch::ensure_indexes(database).await?;
        domain::integrations::service::integration_participant_invite::ensure_indexes(database)
            .await?;
        domain::integrations::service::integration_webhook::ensure_indexes(database).await?;
    }
    let mut login = accounts::AccountLogin::start(db).await?;
    login.workspace = Some(domain::accounts::service::community_group_profiles::select);
    login.notifications = notifications::Routing {
        parameters: Some(common::config::platform_parameters::notifications),
        workspaces: Some(domain::groups::service::group_directory::notification_workspaces),
    };
    let login = std::sync::Arc::new(login);
    let chat_state =
        chat::controller::chats::ChatState::client(&login, domain::chat::config::presentation());
    let registries = notifications::service::scheduled_jobs(db, true);
    let labels = localization::controller::caches(db).await?;
    for registry in &registries {
        let stream = if registry.demo {
            &db.demo_changes
        } else {
            &db.changes
        };
        domain::integrations::service::integration_change_listener::watch(
            stream,
            registry.db.clone(),
        );
        domain::accounts::service::contact_chat_access_workflow::watch(
            stream,
            login.clone(),
            registry.demo,
        );
        domain::integrations::service::integration_encounter_publisher::watch(
            stream,
            registry.clone(),
        );
        domain::administration::service::admin_stats_telemetry_worker::start(
            stream,
            registry.clone(),
            labels[usize::from(registry.demo)].clone(),
            db.redis.clone(),
        );
    }
    let store = media::S3Store::from_env()?.map(std::sync::Arc::new);
    let retries = common::delivery::OutboundRetryWorker::new()?;
    let integration_config =
        myscoutee_base::domain::integrations::controller::integration_settings::Config {
            product: Some(domain::integrations::controller::integration_api::routes),
            webhook: Some(
                myscoutee_base::domain::integrations::controller::integration_webhook::Watch {
                    configure: domain::integrations::service::integration_webhook::configure,
                    send: domain::integrations::service::integration_webhook::send,
                },
            ),
            event_ownership: Some(domain::integrations::service::integration_event_query::owns),
            capabilities: Some(
                domain::integrations::service::group_integration_capabilities::describe,
            ),
            admin_statistics: Some(
                domain::integrations::service::admin_moderation_attention::admin_statistics,
            ),
            summaries: Some(
                domain::integrations::service::participant_statistics::account_summaries,
            ),
            workspace: Some(domain::integrations::service::group_mcp_workspace_access::workspace),
            disable_webhooks: Some(
                domain::integrations::service::integration_webhook::disable_token_webhooks,
            ),
        };
    for worker in myscoutee_base::domain::integrations::controller::integration_webhook::workers(
        &login,
        &registries,
        integration_config,
    ) {
        let stream = if worker.registry.demo {
            &db.demo_changes
        } else {
            &db.changes
        };
        domain::integrations::service::integration_webhook_delivery::register_retries(
            &retries, stream, worker,
        )
        .await?;
    }
    common::config::mongo::admin_projection_signal_outbox::start(db, &registries, &retries).await?;
    accounts::service::deleted_account_purge::start_remote(
        &registries,
        store.clone(),
        domain::accounts::service::deleted_account_purge::AccountPurge::remote()?,
        true,
    )?;
    let observer = accounts::service::profile_status_work::StatusObserver {
        changed: domain::affinity::service::affinity_recompute_task::admin_status_changed,
        support: std::sync::Arc::new({
            let state = chat_state.clone();
            let redis = db.redis.clone();
            move |store, demo, user, message| {
                let state = state.clone();
                let redis = redis.clone();
                Box::pin(async move {
                    let chats = state.for_profile(&store, &redis, demo, &user);
                    domain::chat::service::support_conversation::send_admin_support_message(
                        &chats, &user, &message, "blocked",
                    )
                    .await
                    .is_ok()
                })
            }
        }),
    };
    accounts::service::deleted_account_warning::start(
        &registries,
        labels.clone(),
        domain::accounts::service::deleted_account_purge::AccountPurge::default(),
    );
    let documents = domain::help::config::documents();

    // Construct manual job handles without starting the assets service's timer.
    let deletions = registries
        .iter()
        .map(|registry| media::service::MediaDeletionWorker {
            registry: registry.clone(),
            group: None,
            processor: media::service::MediaDeletionProcessor {
                db: registry.db.clone(),
                store: store.clone(),
                separate_retry_queue: true,
            },
        })
        .collect();
    let routes = accounts::transport::account_consents::routes(db)?
        .merge(accounts::transport::account_devices::routes(db)?)
        .merge(accounts::transport::account_notifications::routes(db)?)
        .merge(
            myscoutee_base::domain::integrations::controller::integration_settings::routes(
                login.clone(),
                integration_config,
                chat_state.clone(),
            )
            .layer(axum::Extension(labels.clone()))
            .layer(axum::Extension(
                domain::integrations::controller::integration_api::ImportResources {
                    store: store.clone(),
                    redis: db.redis.clone(),
                },
            )),
        )
        .merge(platform::controller::operator_update::routes(
            login.clone(),
            "myscoutee",
        )?)
        .merge(platform::controller::operator_configuration::routes(
            login.clone(),
            Some(domain::payments::service::payment_provider::available_providers),
            Some(domain::payments::service::exchange_rate_source::valid_exchange_source),
            labels.clone(),
        ))
        .merge(platform::controller::operator_tls::routes(
            login.clone(),
            "/var/lib/myscoutee/tls",
        ))
        .merge(domain::accounts::controller::routes(
            login.clone(),
            labels.clone(),
        ))
        .merge(
            domain::integrations::controller::integration_participant_claim::routes(login.clone()),
        )
        .merge(
            domain::administration::controller::admin_notification::routes(
                login.clone(),
                &registries,
                deletions,
                chat_state.clone(),
                labels.clone(),
            ),
        )
        .merge(
            domain::administration::controller::admin_moderation::routes(
                login.clone(),
                chat_state.clone(),
                observer.clone(),
            ),
        )
        .merge(accounts::lifecycle::routes(
            login.clone(),
            Some(observer),
            labels.clone(),
        ))
        .merge(accounts::auth::routes(
            login.clone(),
            Some(domain::accounts::service::home_user_profile::read),
            labels.clone(),
        ))
        .merge(domain::administration::controller::admin_affinity_graph::routes(login.clone()))
        .merge(domain::administration::controller::admin_stats::routes(
            login.clone(),
            labels.clone(),
        ))
        .merge(domain::administration::controller::admin_params::routes(
            login.clone(),
            labels.clone(),
        ))
        .merge(domain::administration::controller::admin_help::routes(
            login.clone(),
            documents,
            labels.clone(),
        ))
        .merge(domain::administration::controller::admin_ideas::routes(
            login.clone(),
            documents,
            store.clone(),
        ))
        .merge(platform::routes(
            db,
            Some(payment_simulator_registration_client::demo_provider),
        ))
        .merge(accounts::routes(
            db,
            Some(community_groups::memberships),
            labels,
        ));
    Ok((routes, Some(login)))
}
